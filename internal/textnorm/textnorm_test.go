package textnorm

import "testing"

func TestNormalize(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"Ángel", "angel"},
		{"Angel", "angel"},
		{"ÁNGEL", "angel"},
		{"ángel", "angel"},
		{"canción", "cancion"},
		{"CANCION", "cancion"},
		{"Pingüino", "pinguino"},
		{"pinguino", "pinguino"},
		{"niño", "nino"},
		{"NIÑO", "nino"},
		{"  José   María\t\nLópez  ", "jose maria lopez"},
		{"", ""},
		{"   \t\n  ", ""},
	}

	for _, tc := range tests {
		if got := Normalize(tc.in); got != tc.want {
			t.Errorf("Normalize(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestBuildFTSQuery(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "accented single word", raw: "Ángel", want: `"angel"*`},
		{name: "uppercase multi word", raw: "ÁNGEL Notas", want: `"angel"* "notas"*`},
		{name: "fts5 injection chars", raw: `foo" OR * (bar):^`, want: `"foo"* "or"* "bar"*`},
		{name: "dashes and underscores inside token", raw: "doc_2026-v1 --test", want: `"doc_2026-v1"* "test"*`},
		{name: "only dashes", raw: "--- ___", want: ""},
		{name: "empty string", raw: "", want: ""},
		{name: "only spaces", raw: "   \t\n ", want: ""},
		{name: "only emojis and symbols", raw: "🚀✨!@#$%^&*()", want: ""},
		{name: "emojis mixed with text", raw: "📄 Carta de Ángel ✨", want: `"carta"* "de"* "angel"*`},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := BuildFTSQuery(tc.raw); got != tc.want {
				t.Errorf("BuildFTSQuery(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}
