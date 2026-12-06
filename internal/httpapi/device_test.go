package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUserCodeShape(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		code, err := newUserCode()
		if err != nil {
			t.Fatal(err)
		}
		if len(code) != 8 {
			t.Fatalf("code %q has length %d", code, len(code))
		}
		for _, r := range code {
			if !strings.ContainsRune(userCodeAlphabet, r) {
				t.Fatalf("code %q contains ambiguous character %q", code, r)
			}
		}
		if seen[code] {
			t.Fatalf("duplicate code %q", code)
		}
		seen[code] = true
		if got := formatUserCode(code); got != code[:4]+"-"+code[4:] {
			t.Fatalf("formatUserCode(%q) = %q", code, got)
		}
		if got := normalizeUserCode(formatUserCode(code)); got != code {
			t.Fatalf("normalizeUserCode(format(%q)) = %q", code, got)
		}
	}
}

func TestNormalizeUserCode(t *testing.T) {
	cases := map[string]string{
		"abcd-efgh":    "ABCDEFGH",
		" ABCD EFGH ":  "ABCDEFGH",
		"abcd_efgh":    "ABCDEFGH",
		"ab-cd-ef-gh":  "ABCDEFGH",
		"ABCDEFGHZZZZ": "ABCDEFGH",
		"":             "",
	}
	for in, want := range cases {
		if got := normalizeUserCode(in); got != want {
			t.Errorf("normalizeUserCode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWebAppServesDevicePage(t *testing.T) {
	s := &Server{}
	for _, path := range []string{"/device", "/device/", "/device?code=ABCD-EFGH"} {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		s.handleWebApp(rr, req)
		if rr.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", path, rr.Code)
		}
		if !strings.Contains(rr.Body.String(), "deviceApproveBtn") {
			t.Errorf("GET %s did not return the SPA", path)
		}
	}

	rr := httptest.NewRecorder()
	s.handleWebApp(rr, httptest.NewRequest(http.MethodGet, "/not-a-page", nil))
	if rr.Code != http.StatusNotFound {
		t.Errorf("GET /not-a-page = %d, want 404", rr.Code)
	}
}
