package service

import (
	"context"
	"net/http"
	"strings"

	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/repository"
)

// SearchService validates search parameters and queries the unified FTS5 + normalized search index.
type SearchService struct {
	search *repository.SearchRepository
}

// NewSearchService creates a SearchService.
func NewSearchService(search *repository.SearchRepository) *SearchService {
	return &SearchService{search: search}
}

// Search performs global accent-insensitive, case-insensitive search across files and notes.
func (s *SearchService) Search(ctx context.Context, ownerID string, filter repository.SearchFilter) ([]repository.SearchResultItem, int, error) {
	if filter.Scope == "" {
		filter.Scope = "all"
	}
	switch filter.Scope {
	case "all", "files", "notes":
	default:
		return nil, 0, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "scope debe ser all, files o notes.")
	}

	if filter.DateField == "" {
		filter.DateField = "updated_at"
	}
	switch filter.DateField {
	case "updated_at", "created_at":
	default:
		return nil, 0, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "date_field debe ser updated_at o created_at.")
	}

	if filter.Sort == "" {
		filter.Sort = "relevance"
	}
	switch filter.Sort {
	case "relevance", "updated_desc", "created_desc":
	default:
		return nil, 0, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "sort debe ser relevance, updated_desc o created_desc.")
	}

	if filter.Limit <= 0 {
		filter.Limit = 50
	}
	if filter.Limit > 200 {
		filter.Limit = 200
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	if filter.Tag != "" {
		filter.Tag = strings.ToLower(strings.TrimSpace(filter.Tag))
	}

	return s.search.Search(ctx, ownerID, filter)
}
