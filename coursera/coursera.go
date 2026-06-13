// Package coursera is the library behind the coursera command line:
// the HTTP client, request shaping, and the typed data models for the
// Coursera public catalog API.
//
// The API at https://www.coursera.org/api/courses.v1 is open and requires
// no authentication. Browsing supports pagination via start/limit; the
// linked includes= parameter resolves partner and instructor names in one
// round-trip.
package coursera

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DefaultUserAgent identifies the client to Coursera.
const DefaultUserAgent = "coursera/dev (+https://github.com/tamnd/coursera-cli)"

// Config holds constructor parameters.
type Config struct {
	BaseURL   string
	UserAgent string
	Rate      time.Duration
	Retries   int
	Timeout   time.Duration
}

// DefaultConfig returns sensible defaults.
func DefaultConfig() Config {
	return Config{
		BaseURL:   "https://www.coursera.org",
		UserAgent: DefaultUserAgent,
		Rate:      200 * time.Millisecond,
		Retries:   3,
		Timeout:   30 * time.Second,
	}
}

// Client talks to the Coursera public catalog API.
type Client struct {
	httpClient *http.Client
	userAgent  string
	baseURL    string
	rate       time.Duration
	retries    int
	last       time.Time
}

// NewClient returns a Client with the given config.
func NewClient(cfg Config) *Client {
	return &Client{
		httpClient: &http.Client{Timeout: cfg.Timeout},
		userAgent:  cfg.UserAgent,
		baseURL:    strings.TrimRight(cfg.BaseURL, "/"),
		rate:       cfg.Rate,
		retries:    cfg.Retries,
	}
}

// Course is a single catalog entry returned by the Coursera API.
type Course struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Slug        string `json:"slug"`
	Description string `json:"description"`
	Partner     string `json:"partner"`
	Languages   string `json:"languages"`
	Status      string `json:"status"`
	URL         string `json:"url"`
}

// wire types for the API response

type apiResponse struct {
	Elements []apiCourse `json:"elements"`
	Paging   apiPaging   `json:"paging"`
	Linked   apiLinked   `json:"linked"`
}

type apiCourse struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Slug             string   `json:"slug"`
	Description      string   `json:"description"`
	CourseStatus     string   `json:"courseStatus"`
	PartnerIDs       []string `json:"partnerIds"`
	PrimaryLanguages []string `json:"primaryLanguages"`
}

type apiPaging struct {
	Next  string `json:"next"`
	Total int    `json:"total"`
}

type apiLinked struct {
	Partners    []apiPartner    `json:"partners.v1"`
	Instructors []apiInstructor `json:"instructors.v1"`
}

type apiPartner struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type apiInstructor struct {
	ID       string `json:"id"`
	FullName string `json:"fullName"`
}

// Top returns the first limit courses from the public catalog browse endpoint.
// Results are in the order Coursera serves them (their internal ranking).
func (c *Client) Top(ctx context.Context, limit int) ([]Course, error) {
	if limit <= 0 {
		limit = 20
	}
	rawURL := c.buildBrowseURL(0, limit)
	var resp apiResponse
	if err := c.getJSON(ctx, rawURL, &resp); err != nil {
		return nil, err
	}
	partnerMap := buildPartnerMap(resp.Linked.Partners)
	return toCourses(resp.Elements, partnerMap, c.baseURL), nil
}

// Search fetches courses whose name or description contains query (case-insensitive).
// It pages through the catalog fetching up to maxScan courses until it collects
// limit matches or exhausts the catalog.
func (c *Client) Search(ctx context.Context, query string, limit int) ([]Course, error) {
	if limit <= 0 {
		limit = 10
	}

	q := strings.ToLower(query)
	pageSize := 100
	var out []Course
	start := 0

	for {
		rawURL := c.buildBrowseURL(start, pageSize)
		var resp apiResponse
		if err := c.getJSON(ctx, rawURL, &resp); err != nil {
			return out, err
		}
		partnerMap := buildPartnerMap(resp.Linked.Partners)

		for _, el := range resp.Elements {
			name := strings.ToLower(el.Name)
			desc := strings.ToLower(el.Description)
			slug := strings.ToLower(el.Slug)
			if strings.Contains(name, q) || strings.Contains(desc, q) || strings.Contains(slug, q) {
				co := apiCourseToCourse(el, partnerMap, c.baseURL)
				out = append(out, co)
				if len(out) >= limit {
					return out, nil
				}
			}
		}

		next := resp.Paging.Next
		if next == "" || len(resp.Elements) == 0 {
			break
		}
		n, err := strconv.Atoi(next)
		if err != nil {
			break
		}
		start = n

		// safety: do not scan more than 5000 courses when searching
		if start > 5000 {
			break
		}
	}

	return out, nil
}

func (c *Client) buildBrowseURL(start, limit int) string {
	params := url.Values{}
	params.Set("start", strconv.Itoa(start))
	params.Set("limit", strconv.Itoa(limit))
	params.Set("fields", "name,slug,description,courseStatus,partnerIds,primaryLanguages")
	params.Set("includes", "partnerIds")
	return c.baseURL + "/api/courses.v1?" + params.Encode()
}

func buildPartnerMap(partners []apiPartner) map[string]string {
	m := make(map[string]string, len(partners))
	for _, p := range partners {
		m[p.ID] = p.Name
	}
	return m
}

func toCourses(els []apiCourse, partnerMap map[string]string, baseURL string) []Course {
	out := make([]Course, 0, len(els))
	for _, el := range els {
		out = append(out, apiCourseToCourse(el, partnerMap, baseURL))
	}
	return out
}

func apiCourseToCourse(el apiCourse, partnerMap map[string]string, baseURL string) Course {
	partner := ""
	if len(el.PartnerIDs) > 0 {
		if name, ok := partnerMap[el.PartnerIDs[0]]; ok {
			partner = name
		} else {
			partner = el.PartnerIDs[0]
		}
	}
	langs := strings.Join(el.PrimaryLanguages, ";")
	courseURL := baseURL + "/learn/" + el.Slug
	return Course{
		ID:          el.ID,
		Name:        el.Name,
		Slug:        el.Slug,
		Description: el.Description,
		Partner:     partner,
		Languages:   langs,
		Status:      el.CourseStatus,
		URL:         courseURL,
	}
}

// get fetches a URL with pacing and retries.
func (c *Client) get(ctx context.Context, rawURL string) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt <= c.retries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(backoff(attempt)):
			}
		}
		body, retry, err := c.do(ctx, rawURL)
		if err == nil {
			return body, nil
		}
		lastErr = err
		if !retry {
			return nil, err
		}
	}
	return nil, fmt.Errorf("get %s: %w", rawURL, lastErr)
}

func (c *Client) do(ctx context.Context, rawURL string) ([]byte, bool, error) {
	c.pace()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, true, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return nil, true, fmt.Errorf("http %d", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("http %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, true, err
	}
	return b, false, nil
}

func (c *Client) pace() {
	if c.rate <= 0 {
		return
	}
	if wait := c.rate - time.Since(c.last); wait > 0 {
		time.Sleep(wait)
	}
	c.last = time.Now()
}

func (c *Client) getJSON(ctx context.Context, rawURL string, v any) error {
	body, err := c.get(ctx, rawURL)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("decode %s: %w", rawURL, err)
	}
	return nil
}

func backoff(attempt int) time.Duration {
	d := time.Duration(attempt) * 500 * time.Millisecond
	if d > 5*time.Second {
		d = 5 * time.Second
	}
	return d
}
