package service

import (
	"context"
	"net/http"
	"sync"

	"github.com/exikun00/Nexxa/internal/domain"
)

const (
	maxUserSSEStreams        = 16
	userEventBufferSize      = 64
	maxPublicStreamsPerIP    = 16
	maxPublicStreamsPerToken = 64
	publicEventBufferSize    = 16
)

type originSessionCtxKey struct{}
type originClientCtxKey struct{}

// WithOriginSessionID attaches the caller's session ID to ctx so emitted SSE events can
// identify which session originated a mutation.
func WithOriginSessionID(ctx context.Context, sessionID string) context.Context {
	if sessionID == "" {
		return ctx
	}
	return context.WithValue(ctx, originSessionCtxKey{}, sessionID)
}

// OriginSessionIDFromContext retrieves the session ID attached via WithOriginSessionID.
func OriginSessionIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(originSessionCtxKey{}).(string)
	return v
}

// WithOriginClientID attaches the caller's per-tab/client correlation ID to ctx so emitted SSE
// events can identify the exact tab or client instance that originated a mutation.
func WithOriginClientID(ctx context.Context, clientID string) context.Context {
	if clientID == "" {
		return ctx
	}
	return context.WithValue(ctx, originClientCtxKey{}, clientID)
}

// OriginClientIDFromContext retrieves the client correlation ID attached via WithOriginClientID.
func OriginClientIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(originClientCtxKey{}).(string)
	return v
}

func attachOriginClientID(ctx context.Context, payload map[string]any) map[string]any {
	if cid := OriginClientIDFromContext(ctx); cid != "" {
		payload["origin_client_id"] = cid
	}
	return payload
}

// RealtimeEvent represents one typed SSE message dispatched through EventHub.
type RealtimeEvent struct {
	Type string
	Data any
}

type userSubscriber struct {
	seq       uint64
	userID    string
	sessionID string
	familyID  string
	ch        chan RealtimeEvent
}

type publicShareSubscriber struct {
	token    string
	ownerID  string
	clientIP string
	ch       chan RealtimeEvent
}

// EventHub fans out real-time authenticated user events and lightweight public share events
// over SSE. It is concurrency-safe, enforces connection caps, and supports clean shutdown via Close.
type EventHub struct {
	mu         sync.RWMutex
	closed     bool
	nextSeq    uint64
	userSubs   map[*userSubscriber]struct{}
	publicSubs map[*publicShareSubscriber]struct{}
}

// NewEventHub creates an initialized EventHub.
func NewEventHub() *EventHub {
	return &EventHub{
		userSubs:   make(map[*userSubscriber]struct{}),
		publicSubs: make(map[*publicShareSubscriber]struct{}),
	}
}

// SubscribeUser registers an authenticated SSE client bound to (userID, sessionID, familyID).
// Enforces a per-user cap of 16 concurrent streams by evicting the oldest stream when exceeded.
func (h *EventHub) SubscribeUser(userID, sessionID, familyID string) (<-chan RealtimeEvent, func()) {
	sub := &userSubscriber{
		userID:    userID,
		sessionID: sessionID,
		familyID:  familyID,
		ch:        make(chan RealtimeEvent, userEventBufferSize),
	}

	h.mu.Lock()
	if h.closed {
		close(sub.ch)
		h.mu.Unlock()
		return sub.ch, func() {}
	}
	h.nextSeq++
	sub.seq = h.nextSeq

	// Enforce maxUserSSEStreams per user by closing and evicting the oldest active stream.
	var (
		count  int
		oldest *userSubscriber
	)
	for existing := range h.userSubs {
		if existing.userID != userID {
			continue
		}
		count++
		if oldest == nil || existing.seq < oldest.seq {
			oldest = existing
		}
	}
	if count >= maxUserSSEStreams && oldest != nil {
		delete(h.userSubs, oldest)
		deliverPriority(oldest.ch, RealtimeEvent{
			Type: "stream.evicted",
			Data: map[string]string{"reason": "too_many_connections"},
		})
		close(oldest.ch)
	}

	h.userSubs[sub] = struct{}{}
	h.mu.Unlock()

	var once sync.Once
	unsubscribe := func() {
		once.Do(func() {
			h.mu.Lock()
			delete(h.userSubs, sub)
			h.mu.Unlock()
		})
	}
	return sub.ch, unsubscribe
}

// SubscribePublicShare registers a lightweight public SSE listener for theme changes and share revocation.
// Enforces per-IP and per-token concurrency limits.
func (h *EventHub) SubscribePublicShare(token, ownerID, clientIP string) (<-chan RealtimeEvent, func(), error) {
	sub := &publicShareSubscriber{
		token:    token,
		ownerID:  ownerID,
		clientIP: clientIP,
		ch:       make(chan RealtimeEvent, publicEventBufferSize),
	}

	h.mu.Lock()
	if h.closed {
		close(sub.ch)
		h.mu.Unlock()
		return sub.ch, func() {}, nil
	}

	var ipCount, tokenCount int
	for existing := range h.publicSubs {
		if clientIP != "" && existing.clientIP == clientIP {
			ipCount++
		}
		if existing.token == token {
			tokenCount++
		}
	}
	if (clientIP != "" && ipCount >= maxPublicStreamsPerIP) || tokenCount >= maxPublicStreamsPerToken {
		h.mu.Unlock()
		return nil, func() {}, domain.NewError(
			http.StatusTooManyRequests,
			domain.ErrCodeRateLimitExceeded,
			"Demasiadas conexiones simultáneas para este enlace.",
		)
	}

	h.publicSubs[sub] = struct{}{}
	h.mu.Unlock()

	var once sync.Once
	unsubscribe := func() {
		once.Do(func() {
			h.mu.Lock()
			delete(h.publicSubs, sub)
			h.mu.Unlock()
		})
	}
	return sub.ch, unsubscribe, nil
}

// PublishUser broadcasts a typed event to every active SSE stream belonging to userID.
// Slow clients whose buffer fills receive a non-blocking resync_required event instead of blocking others.
func (h *EventHub) PublishUser(userID, eventType string, data any) {
	if h == nil || userID == "" || eventType == "" {
		return
	}
	if data == nil {
		data = map[string]any{}
	}
	ev := RealtimeEvent{Type: eventType, Data: data}

	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.closed {
		return
	}
	for sub := range h.userSubs {
		if sub.userID == userID {
			deliverNonBlocking(sub.ch, ev)
		}
	}
}

// NotifySessionRevoked notifies all listeners bound to sessionID.
func (h *EventHub) NotifySessionRevoked(sessionID, reason string) {
	if h == nil || sessionID == "" {
		return
	}
	if reason == "" {
		reason = "session_revoked"
	}
	ev := RealtimeEvent{
		Type: "session.revoked",
		Data: map[string]string{"reason": reason},
	}

	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.closed {
		return
	}
	for sub := range h.userSubs {
		if sub.sessionID == sessionID {
			deliverPriority(sub.ch, ev)
		}
	}
}

// NotifyFamilyRevoked notifies ONLY listeners whose session belongs to familyID
// (used on refresh-token reuse detection so unrelated active devices are never disconnected).
func (h *EventHub) NotifyFamilyRevoked(userID, familyID, reason string) {
	if h == nil || userID == "" || familyID == "" {
		return
	}
	if reason == "" {
		reason = "token_reuse_detected"
	}
	ev := RealtimeEvent{
		Type: "session.revoked",
		Data: map[string]string{"reason": reason},
	}

	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.closed {
		return
	}
	for sub := range h.userSubs {
		if sub.userID == userID && sub.familyID == familyID {
			deliverPriority(sub.ch, ev)
		}
	}
}

// NotifyUserSessionsRevokedExcept notifies all listeners for userID except keepSessionID.
func (h *EventHub) NotifyUserSessionsRevokedExcept(userID, keepSessionID, reason string) {
	if h == nil || userID == "" {
		return
	}
	if reason == "" {
		reason = "session_revoked"
	}
	ev := RealtimeEvent{
		Type: "session.revoked",
		Data: map[string]string{"reason": reason},
	}

	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.closed {
		return
	}
	for sub := range h.userSubs {
		if sub.userID == userID && sub.sessionID != keepSessionID {
			deliverPriority(sub.ch, ev)
		}
	}
}

// NotifyUserSessionsRevokedExceptFamily notifies all listeners for userID whose familyID != keepFamilyID.
func (h *EventHub) NotifyUserSessionsRevokedExceptFamily(userID, keepFamilyID, reason string) {
	if h == nil || userID == "" {
		return
	}
	if reason == "" {
		reason = "session_revoked"
	}
	ev := RealtimeEvent{
		Type: "session.revoked",
		Data: map[string]string{"reason": reason},
	}

	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.closed {
		return
	}
	for sub := range h.userSubs {
		if sub.userID == userID && (keepFamilyID == "" || sub.familyID != keepFamilyID) {
			deliverPriority(sub.ch, ev)
		}
	}
}

// PublishOwnerThemeUpdated pushes live theme changes to all open public share streams owned by ownerID.
func (h *EventHub) PublishOwnerThemeUpdated(ownerID string, themeColor domain.ThemeColor, themeMode domain.ThemeMode) {
	if h == nil || ownerID == "" {
		return
	}
	ev := RealtimeEvent{
		Type: "theme.updated",
		Data: map[string]any{
			"theme_color": themeColor,
			"theme_mode":  themeMode,
		},
	}

	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.closed {
		return
	}
	for sub := range h.publicSubs {
		if sub.ownerID == ownerID {
			deliverNonBlocking(sub.ch, ev)
		}
	}
}

// PublishShareRevoked notifies public share listeners that their share token was permanently deleted.
func (h *EventHub) PublishShareRevoked(tokens ...string) {
	if h == nil || len(tokens) == 0 {
		return
	}
	tokenSet := make(map[string]struct{}, len(tokens))
	for _, t := range tokens {
		if t != "" {
			tokenSet[t] = struct{}{}
		}
	}
	if len(tokenSet) == 0 {
		return
	}

	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.closed {
		return
	}
	for sub := range h.publicSubs {
		if _, ok := tokenSet[sub.token]; ok {
			deliverPriority(sub.ch, RealtimeEvent{
				Type: "share.revoked",
				Data: map[string]string{"token": sub.token},
			})
		}
	}
}

// Close closes every active user and public share subscriber channel so SSE handlers exit cleanly.
func (h *EventHub) Close() {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.closed = true
	for sub := range h.userSubs {
		close(sub.ch)
		delete(h.userSubs, sub)
	}
	for sub := range h.publicSubs {
		close(sub.ch)
		delete(h.publicSubs, sub)
	}
}

func deliverNonBlocking(ch chan RealtimeEvent, ev RealtimeEvent) {
	select {
	case ch <- ev:
		return
	default:
	}
	// Buffer full: drop one oldest queued event and signal resync_required cleanly.
	select {
	case <-ch:
	default:
	}
	select {
	case ch <- RealtimeEvent{Type: "resync_required", Data: map[string]any{}}:
	default:
	}
}

func deliverPriority(ch chan RealtimeEvent, ev RealtimeEvent) {
	select {
	case ch <- ev:
		return
	default:
	}
	select {
	case <-ch:
	default:
	}
	select {
	case ch <- ev:
	default:
	}
}
