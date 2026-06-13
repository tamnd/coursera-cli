package coursera_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tamnd/coursera-cli/coursera"
)

func TestNewClientDefaults(t *testing.T) {
	cfg := coursera.DefaultConfig()
	c := coursera.NewClient(cfg)
	if c == nil {
		t.Fatal("NewClient returned nil")
	}
}

func TestTopReturnsCoursesFromAPI(t *testing.T) {
	payload := map[string]any{
		"elements": []map[string]any{
			{
				"id":               "abc123",
				"name":             "Introduction to Python",
				"slug":             "python-intro",
				"description":      "Learn Python basics.",
				"courseStatus":     "launched",
				"partnerIds":       []string{"42"},
				"primaryLanguages": []string{"en"},
			},
			{
				"id":               "def456",
				"name":             "Machine Learning",
				"slug":             "machine-learning",
				"description":      "Stanford ML course.",
				"courseStatus":     "launched",
				"partnerIds":       []string{"1"},
				"primaryLanguages": []string{"en"},
			},
		},
		"paging": map[string]any{"next": "2", "total": 2},
		"linked": map[string]any{
			"partners.v1": []map[string]any{
				{"id": "42", "name": "University of Michigan"},
				{"id": "1", "name": "Stanford University"},
			},
		},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" {
			t.Error("request carried no User-Agent")
		}
		if r.Header.Get("Accept") == "" {
			t.Error("request carried no Accept header")
		}
		w.Header().Set("Content-Type", "application/json")
		enc := json.NewEncoder(w)
		_ = enc.Encode(payload)
	}))
	defer srv.Close()

	cfg := coursera.DefaultConfig()
	cfg.BaseURL = srv.URL
	cfg.Rate = 0
	c := coursera.NewClient(cfg)

	courses, err := c.Top(context.Background(), 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(courses) != 2 {
		t.Fatalf("got %d courses, want 2", len(courses))
	}
	if courses[0].Name != "Introduction to Python" {
		t.Errorf("first course name = %q", courses[0].Name)
	}
	if courses[0].Partner != "University of Michigan" {
		t.Errorf("partner = %q, want %q", courses[0].Partner, "University of Michigan")
	}
	if !strings.Contains(courses[0].URL, "python-intro") {
		t.Errorf("URL = %q, expected slug", courses[0].URL)
	}
	if courses[1].Partner != "Stanford University" {
		t.Errorf("second course partner = %q", courses[1].Partner)
	}
}

func TestSearchFiltersMatchingCourses(t *testing.T) {
	payload := map[string]any{
		"elements": []map[string]any{
			{
				"id":               "x1",
				"name":             "Python for Data Science",
				"slug":             "python-data-science",
				"description":      "Use Python to analyze data.",
				"courseStatus":     "launched",
				"partnerIds":       []string{"99"},
				"primaryLanguages": []string{"en"},
			},
			{
				"id":               "x2",
				"name":             "Advanced Databases",
				"slug":             "advanced-databases",
				"description":      "SQL and NoSQL systems.",
				"courseStatus":     "launched",
				"partnerIds":       []string{"99"},
				"primaryLanguages": []string{"en"},
			},
			{
				"id":               "x3",
				"name":             "Python Machine Learning",
				"slug":             "python-ml",
				"description":      "ML algorithms in Python.",
				"courseStatus":     "launched",
				"partnerIds":       []string{"99"},
				"primaryLanguages": []string{"en"},
			},
		},
		"paging": map[string]any{"next": "", "total": 3},
		"linked": map[string]any{
			"partners.v1": []map[string]any{
				{"id": "99", "name": "Test University"},
			},
		},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		enc := json.NewEncoder(w)
		_ = enc.Encode(payload)
	}))
	defer srv.Close()

	cfg := coursera.DefaultConfig()
	cfg.BaseURL = srv.URL
	cfg.Rate = 0
	c := coursera.NewClient(cfg)

	results, err := c.Search(context.Background(), "python", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2 (python courses only)", len(results))
	}
	for _, co := range results {
		if !strings.Contains(strings.ToLower(co.Name), "python") &&
			!strings.Contains(strings.ToLower(co.Description), "python") {
			t.Errorf("non-python course included: %q", co.Name)
		}
	}
}

func TestGetRetriesOn503(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if hits < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		payload := map[string]any{
			"elements": []map[string]any{},
			"paging":   map[string]any{"total": 0},
			"linked":   map[string]any{},
		}
		_ = json.NewEncoder(w).Encode(payload)
	}))
	defer srv.Close()

	cfg := coursera.DefaultConfig()
	cfg.BaseURL = srv.URL
	cfg.Rate = 0
	cfg.Retries = 5
	c := coursera.NewClient(cfg)

	start := time.Now()
	_, err := c.Top(context.Background(), 5)
	if err != nil {
		t.Fatal(err)
	}
	if hits != 3 {
		t.Errorf("server saw %d hits, want 3", hits)
	}
	if time.Since(start) < 500*time.Millisecond {
		t.Error("retries did not back off")
	}
}

func TestCourseURL(t *testing.T) {
	payload := map[string]any{
		"elements": []map[string]any{
			{
				"id":               "z1",
				"name":             "Test Course",
				"slug":             "test-course-slug",
				"description":      "A test.",
				"courseStatus":     "launched",
				"partnerIds":       []string{},
				"primaryLanguages": []string{"en"},
			},
		},
		"paging": map[string]any{"total": 1},
		"linked": map[string]any{},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(payload)
	}))
	defer srv.Close()

	cfg := coursera.DefaultConfig()
	cfg.BaseURL = srv.URL
	cfg.Rate = 0
	c := coursera.NewClient(cfg)

	courses, err := c.Top(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(courses) == 0 {
		t.Fatal("no courses returned")
	}
	want := srv.URL + "/learn/test-course-slug"
	if courses[0].URL != want {
		t.Errorf("URL = %q, want %q", courses[0].URL, want)
	}
}
