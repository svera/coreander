package webserver_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
	"github.com/gofiber/fiber/v3"
	"github.com/spf13/afero"
	"github.com/svera/coreander/v5/internal/datasource/biblioreads"
	"github.com/svera/coreander/v5/internal/index"
	"github.com/svera/coreander/v5/internal/metadata"
	"github.com/svera/coreander/v5/internal/webserver"
	"github.com/svera/coreander/v5/internal/webserver/controller/search"
	"github.com/svera/coreander/v5/internal/webserver/infrastructure"
)

func TestParseDocumentSize(t *testing.T) {
	tests := []struct {
		name, query                        string
		timeFrom, timeTo, pageFrom, pageTo float64
		status                             int
	}{
		{"both legacy ranges", "?est-read-time-from=1&pages-to=80", 1, 0, 0, 80, 200},
		{"new time overrides legacy", "?size-type=reading-time&size-from=3&size-to=1&pages-from=40", 1, 3, 0, 0, 200},
		{"new pages overrides legacy", "?size-type=pages&size-to=80&est-read-time-from=1", 0, 0, 0, 80, 200},
		{"empty new type preserves legacy", "?size-type=&size-from=3&pages-from=40", 0, 0, 40, 0, 200},
		{"invalid unit", "?size-type=unknown&size-from=1", 0, 0, 0, 0, 400},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := fiber.New()
			var fields index.SearchFields
			app.Get("/", func(c fiber.Ctx) error {
				var err error
				fields, err = search.ParseDocumentSearchQuery(c, 250)
				return err
			})
			resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/"+tt.query, nil))
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tt.status {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tt.status)
			}
			if fields.EstReadTimeFrom != tt.timeFrom || fields.EstReadTimeTo != tt.timeTo ||
				fields.PagesFrom != tt.pageFrom || fields.PagesTo != tt.pageTo {
				t.Fatalf("unexpected ranges: %+v", fields)
			}
		})
	}
}

func TestLanguageFilterVisibility(t *testing.T) {
	cases := []struct {
		name      string
		files     []string
		languages []string
	}{
		{name: "no languages"},
		{
			name:      "one language",
			files:     []string{"testdata/library/metadata.epub"},
			languages: []string{"en"},
		},
		{
			name:      "multiple languages",
			files:     []string{"testdata/library/metadata.epub", "testdata/library/quijote.epub"},
			languages: []string{"en", "es"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var appFS afero.Fs = afero.NewMemMapFs()
			if len(tc.files) > 0 {
				appFS = loadFilesInMemoryFs(tc.files)
			}
			db := infrastructure.Connect(":memory:", 250)
			app := bootstrapApp(db, &infrastructure.NoEmail{}, appFS, webserver.Config{})

			for _, path := range []string{"/", "/search?type=documents&language=en"} {
				t.Run(path, func(t *testing.T) {
					req, err := http.NewRequest(http.MethodGet, path, nil)
					if err != nil {
						t.Fatal(err)
					}
					response, err := app.Test(req)
					if err != nil {
						t.Fatal(err)
					}
					defer response.Body.Close()
					if response.StatusCode != http.StatusOK {
						t.Fatalf("Expected status %d, received %d", http.StatusOK, response.StatusCode)
					}
					doc, err := goquery.NewDocumentFromReader(response.Body)
					if err != nil {
						t.Fatal(err)
					}

					filters := doc.Find(`select[name="language"]`)
					if len(tc.languages) <= 1 {
						if filters.Length() != 0 {
							t.Error("Expected no language dropdown with fewer than two languages")
						}
						return
					}

					selectors := []string{"#language"}
					if path != "/" {
						selectors = append(selectors, "#sidebar-language")
					}
					for _, selector := range selectors {
						filter := doc.Find(selector)
						if filter.Length() != 1 {
							t.Errorf("Expected language dropdown %s", selector)
							continue
						}
						if got := filter.Find("option").Length(); got != len(tc.languages)+1 {
							t.Errorf("Expected all-languages option and %d languages, got %d options", len(tc.languages), got)
						}
						for _, language := range tc.languages {
							if filter.Find(`option[value="`+language+`"]`).Length() != 1 {
								t.Errorf("Expected %s option in %s", language, selector)
							}
						}
					}
					if path != "/" && doc.Find(`#sidebar-language option[value="en"][selected]`).Length() != 1 {
						t.Error("Expected selected language to be preserved")
					}
				})
			}
		})
	}
}

func TestSizeFilterRendering(t *testing.T) {
	tests := []struct {
		name        string
		files       []string
		path        string
		time, pages bool
		selected    string
		from, to    string
	}{
		{"no formats", nil, "/search?est-read-time-from=2&pages-to=100", false, false, "", "", ""},
		{"epub only", []string{"testdata/library/metadata.epub"}, "/", true, false, "reading-time", "", ""},
		{"pdf only", []string{"testdata/library/metadata.pdf"}, "/", false, true, "pages", "", ""},
		{"both formats", []string{"testdata/library/metadata.epub", "testdata/library/metadata.pdf"}, "/search?size-type=pages&size-from=20", true, true, "pages", "20", ""},
		{"legacy time", []string{"testdata/library/metadata.epub", "testdata/library/metadata.pdf"}, "/search?est-read-time-from=2", true, true, "reading-time", "2", ""},
		{"legacy time upper bound", []string{"testdata/library/metadata.epub", "testdata/library/metadata.pdf"}, "/search?est-read-time-to=3", true, true, "reading-time", "", "3"},
		{"legacy pages", []string{"testdata/library/metadata.epub", "testdata/library/metadata.pdf"}, "/search?pages-to=100", true, true, "pages", "", "100"},
		{"both legacy ranges", []string{"testdata/library/metadata.epub", "testdata/library/metadata.pdf"}, "/search?est-read-time-from=2&pages-to=100", true, true, "reading-time", "2", ""},
		{"unavailable legacy range", []string{"testdata/library/metadata.pdf"}, "/search?est-read-time-from=2", false, true, "pages", "", ""},
		{"both ranges with only pdf", []string{"testdata/library/metadata.pdf"}, "/search?est-read-time-from=2&pages-to=100", false, true, "pages", "", "100"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fs := loadFilesInMemoryFs(tt.files)
			cfg := defaultTestConfig()
			cfg.TextRankEnabled = true
			app := bootstrapApp(infrastructure.Connect(":memory:", 250), &infrastructure.NoEmail{}, fs, cfg)
			req := httptest.NewRequest(http.MethodGet, tt.path, nil)
			req.Header.Set("Accept-Language", "en")
			resp, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d", resp.StatusCode)
			}
			doc, err := goquery.NewDocumentFromReader(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			prefix := "#document-search-filters"
			if tt.path != "/" {
				prefix = "#document-search-filters-sidebar"
			}
			filter := doc.Find(prefix + " .size-filter")
			if got := filter.Find(".size-unit").Length() > 0; got != (tt.time || tt.pages) {
				t.Fatalf("size control visible = %v", got)
			}
			if (tt.time || tt.pages) && filter.Find(".input-group > .size-unit-addon > select.size-unit").Length() != 1 {
				t.Error("expected the unit selector inside an input-group add-on")
			}
			for value, want := range map[string]bool{"reading-time": tt.time, "pages": tt.pages} {
				if got := filter.Find(`option[value="`+value+`"]`).Length() > 0; got != want {
					t.Errorf("%s option present = %v", value, got)
				}
			}
			if tt.selected != "" && filter.Find(`option[value="`+tt.selected+`"][selected]`).Length() != 1 {
				t.Errorf("expected selected unit %s", tt.selected)
			}
			if tt.time && strings.TrimSpace(filter.Find(`option[value="reading-time"]`).Text()) != "Hours" {
				t.Error("expected reading time option to show Hours")
			}
			if tt.selected != "" {
				visibleHelp := filter.Find(".size-help:not([hidden])")
				if visibleHelp.Length() != 1 {
					t.Errorf("expected one visible size instruction, got %d", visibleHelp.Length())
				} else if value, _ := visibleHelp.Attr("data-size-help"); value != tt.selected {
					t.Errorf("visible instruction is for %q, want %q", value, tt.selected)
				}
			}
			if doc.Find(`[name="est-read-time-from"], [name="est-read-time-to"], [name="pages-from"], [name="pages-to"]`).Length() != 0 {
				t.Error("legacy query parameters must not be rendered as form fields")
			}
			if tt.selected != "" {
				for name, want := range map[string]string{"size-from": tt.from, "size-to": tt.to} {
					if value, _ := filter.Find(`input[name="` + name + `"]`).Attr("value"); value != want {
						t.Errorf("%s = %q, want %q", name, value, want)
					}
				}
				wantType := ""
				if tt.from != "" || tt.to != "" {
					wantType = tt.selected
				}
				if value, _ := filter.Find(`input[name="size-type"]`).Attr("value"); value != wantType {
					t.Errorf("size-type = %q, want %q", value, wantType)
				}
			}
		})
	}
}

func TestUnifiedSearch(t *testing.T) {
	db := infrastructure.Connect(":memory:", 250)
	smtpMock := &infrastructure.SMTPMock{}
	appFS := loadDirInMemoryFs("testdata/library")

	app := bootstrapApp(db, smtpMock, appFS, webserver.Config{})

	req, err := http.NewRequest(http.MethodGet, "/search?search=john&type=documents", nil)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err.Error())
	}
	response, err := app.Test(req)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err.Error())
	}
	if response.StatusCode != http.StatusOK {
		t.Errorf("Expected status %d, received %d", http.StatusOK, response.StatusCode)
	}

	doc, err := goquery.NewDocumentFromReader(response.Body)
	if err != nil {
		t.Fatal(err)
	}

	if documentResults := doc.Find("#list .list-group-item").Length(); documentResults == 0 {
		t.Error("Expected document search results for john")
	}

	req, err = http.NewRequest(http.MethodGet, "/search?search=john&type=authors", nil)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err.Error())
	}
	response, err = app.Test(req)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err.Error())
	}
	if response.StatusCode != http.StatusOK {
		t.Errorf("Expected status %d, received %d", http.StatusOK, response.StatusCode)
	}

	doc, err = goquery.NewDocumentFromReader(response.Body)
	if err != nil {
		t.Fatal(err)
	}

	if authorResults := doc.Find("#list .list-group-item").Length(); authorResults == 0 {
		t.Error("Expected author search results for john")
	}
}

func TestEmptyFilteredResultsLayout(t *testing.T) {
	app := bootstrapApp(infrastructure.Connect(":memory:", 250), &infrastructure.NoEmail{},
		loadDirInMemoryFs("testdata/library"), webserver.Config{})
	cookie, err := login(app, "admin@example.com", "admin", t)
	if err != nil {
		t.Fatal(err)
	}
	response, err := highlight(cookie, app, "john-doe-test-epub", http.MethodPost, t)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("highlight status = %d", response.StatusCode)
	}

	for _, tc := range []struct {
		name, path, header string
		empty              bool
	}{
		{"documents empty", "/search?type=documents&search=nonexistentterm", "#list-header", true},
		{"documents results", "/search?type=documents&search=john", "#list-header", false},
		{"authors empty", "/search?type=authors&search=nonexistentterm", "#list-header", true},
		{"authors results", "/search?type=authors&search=john", "#list-header", false},
		{"author empty", "/authors/john-doe?subjects=non-existing-subject", "#author-list-header", true},
		{"author results", "/authors/john-doe", "#author-list-header", false},
		{"series empty", "/series/the-lord-of-the-rings?subjects=non-existing-subject", "#series-list-header", true},
		{"series results", "/series/the-lord-of-the-rings", "#series-list-header", false},
		{"similar empty", "/documents/john-doe-test-epub/similar?subjects=non-existing-subject", "#list-header", true},
		{"highlights empty", "/highlights?subjects=non-existing-subject", "#highlight-list-header", true},
		{"highlights results", "/highlights", "#highlight-list-header", false},
	} {
		for _, fragment := range []bool{false, true} {
			name := tc.name
			if fragment {
				name += " fragment"
			}
			t.Run(name, func(t *testing.T) {
				req := mustGetRequest(t, tc.path)
				req.AddCookie(cookie)
				if fragment {
					req.Header.Set("HX-Request", "true")
				}
				response, err := app.Test(req)
				if err != nil {
					t.Fatal(err)
				}
				defer response.Body.Close()
				if response.StatusCode != http.StatusOK {
					t.Fatalf("status = %d", response.StatusCode)
				}
				doc, err := goquery.NewDocumentFromReader(response.Body)
				if err != nil {
					t.Fatal(err)
				}
				list := "#list"
				if fragment {
					list = "#list-fragment-body"
				} else {
					layout := doc.Find(".search-results-layout")
					if layout.Find("#search-filters-form").Length() != 1 ||
						layout.Find("#search-filters-sidebar-col + .search-results-content").Length() != 1 {
						t.Error("expected one filter form before the results in the layout")
					}
				}
				if got := doc.Find(list+" .search-empty-state").Length() == 1; got != tc.empty {
					t.Errorf("empty-state marker = %v, want %v", got, tc.empty)
				}
				hasMobileFilters := doc.Find(tc.header+` button[data-bs-toggle="offcanvas"]`).Length() != 0
				if tc.empty && hasMobileFilters {
					t.Error("unexpected mobile filters button with no results")
				}
				if !tc.empty && !hasMobileFilters {
					t.Error("missing mobile filters button with results")
				}
			})
		}
	}
}

func TestSearchTabEndpoints(t *testing.T) {
	app := bootstrapApp(infrastructure.Connect(":memory:", 250), &infrastructure.NoEmail{},
		loadDirInMemoryFs("testdata/library"), webserver.Config{})

	for _, path := range []string{
		"/documents?type=documents&subjects=ensayo&sort-by=relevance",
		"/authors?search=john",
		"/search?type=documents&search=john",
	} {
		t.Run(path, func(t *testing.T) {
			response, err := app.Test(mustGetRequest(t, path))
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if response.StatusCode != http.StatusOK {
				t.Fatalf("unexpected status %d", response.StatusCode)
			}
			doc, err := goquery.NewDocumentFromReader(response.Body)
			if err != nil {
				t.Fatal(err)
			}

			endpoint := doc.Find("#list").AttrOr("hx-get", "")
			if endpoint != "/search" {
				t.Fatalf("expected type-aware results endpoint /search, got %q", endpoint)
			}
			if action := doc.Find("#search-filters-form").AttrOr("action", ""); action != endpoint {
				t.Fatalf("expected filter action %q, got %q", endpoint, action)
			}

			for _, searchType := range []string{"authors", "documents"} {
				req := mustGetRequest(t, endpoint+"?type="+searchType+"&search=john&subjects=ensayo&sort-by=relevance")
				req.Header.Set("HX-Request", "true")
				response, err := app.Test(req)
				if err != nil {
					t.Fatal(err)
				}
				defer response.Body.Close()
				if response.StatusCode != http.StatusOK {
					t.Fatalf("unexpected status %d switching to %s", response.StatusCode, searchType)
				}
				fragment, err := goquery.NewDocumentFromReader(response.Body)
				if err != nil {
					t.Fatal(err)
				}
				if fragment.Find(`#search-results-tabs [data-search-type-tab="`+searchType+`"].active`).Length() != 1 {
					t.Errorf("expected active %s results tab", searchType)
				}
				if searchType == "authors" {
					if fragment.Find(`#list-fragment-body h2 a[href="/authors/john-doe"]`).Length() != 1 {
						t.Error("expected John Doe author result after switching from a subject search")
					}
					if fragment.Find(`#list-fragment-body h2 a[href^="/documents/"]`).Length() != 0 {
						t.Error("expected no document results on the authors tab")
					}
				}
			}
		})
	}
}

func TestDataSourceScoreSortOptions(t *testing.T) {
	paths := []struct {
		name string
		url  string
	}{
		{name: "document search", url: "/search?type=documents&"},
		{name: "author documents", url: "/authors/john-doe?"},
		{name: "series documents", url: "/series/the-lord-of-the-rings?"},
	}
	modes := []struct {
		name string
		htmx bool
	}{
		{name: "full page"},
		{name: "fragment", htmx: true},
	}

	for _, configured := range []bool{false, true} {
		name := "without review sources"
		directions := []string{""}
		if configured {
			name = "with review sources"
			directions = []string{"asc", "desc"}
		}
		t.Run(name, func(t *testing.T) {
			cfg := defaultTestConfig()
			cfg.ReviewSourceConfigured = configured
			app := bootstrapApp(infrastructure.Connect(":memory:", 250), &infrastructure.NoEmail{},
				loadDirInMemoryFs("testdata/library"), cfg)

			for _, path := range paths {
				for _, mode := range modes {
					for _, direction := range directions {
						name := path.name + "/" + mode.name
						selected := ""
						if direction != "" {
							selected = "review-score-" + direction
							name += "/" + direction
						}
						t.Run(name, func(t *testing.T) {
							url := path.url
							if selected != "" {
								url += "sort-by=" + selected
							}
							req := mustGetRequest(t, url)
							if mode.htmx {
								req.Header.Set("HX-Request", "true")
							}
							response, err := app.Test(req)
							if err != nil {
								t.Fatal(err)
							}
							defer response.Body.Close()
							if response.StatusCode != http.StatusOK {
								t.Fatalf("unexpected status %d", response.StatusCode)
							}
							doc, err := goquery.NewDocumentFromReader(response.Body)
							if err != nil {
								t.Fatal(err)
							}
							wantCount := 0
							if configured {
								wantCount = 1
							}
							for _, value := range []string{"review-score-asc", "review-score-desc"} {
								if got := doc.Find(`#sort-by option[value="` + value + `"]`).Length(); got != wantCount {
									t.Errorf("score sort option %q count = %d, want %d", value, got, wantCount)
								}
							}
							if selected != "" && doc.Find(`#sort-by option[value="`+selected+`"][selected]`).Length() != 1 {
								t.Errorf("expected selected option %q", selected)
							}
						})
					}
				}
			}
		})
	}
}

func TestReviewScoreFilter(t *testing.T) {
	db := infrastructure.Connect(":memory:", 250)
	cfg := defaultTestConfig()
	cfg.ReviewSourceConfigured = true
	app := bootstrapApp(db, &infrastructure.NoEmail{}, loadDirInMemoryFs("testdata/library"), cfg)

	homeResponse, err := app.Test(mustGetRequest(t, "/"))
	if err != nil {
		t.Fatal(err)
	}
	defer homeResponse.Body.Close()
	homeDoc, err := goquery.NewDocumentFromReader(homeResponse.Body)
	if err != nil {
		t.Fatal(err)
	}
	if homeDoc.Find(`select[name="review-score-from"]`).Length() == 0 {
		t.Fatal("review score filter must be visible on home search when a review source is configured")
	}

	response, err := app.Test(mustGetRequest(t, "/search?type=documents&review-score-from=4&review-score-to=5"))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("Expected status %d, received %d", http.StatusOK, response.StatusCode)
	}
	doc, err := goquery.NewDocumentFromReader(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []struct {
		name  string
		value string
	}{
		{name: "review-score-from", value: "4"},
		{name: "review-score-to", value: ""},
	} {
		selects := doc.Find(`select[name="` + field.name + `"]`)
		if selects.Length() == 0 {
			t.Errorf("Expected data-source score filter %q", field.name)
			continue
		}
		selects.Each(func(_ int, selectBox *goquery.Selection) {
			if got, _ := selectBox.Find("option[selected]").Attr("value"); got != field.value {
				t.Errorf("Expected %s value %q, got %q", field.name, field.value, got)
			}
			options := selectBox.Find("option").Map(func(i int, option *goquery.Selection) string {
				value, _ := option.Attr("value")
				wantLabel := ""
				switch value {
				case "0":
					if strings.TrimSpace(option.Text()) == "" {
						t.Errorf("Expected a label for %s no-score option", field.name)
					}
					wantLabel = option.Text()
				case "1", "2", "3", "4", "5":
					wantLabel = value + " " + strings.Repeat("\u2605", i-1)
				}
				if option.Text() != wantLabel {
					t.Errorf("Expected %s option %q label %q, got %q", field.name, value, wantLabel, option.Text())
				}
				return value
			})
			if strings.Join(options, ",") != ",0,1,2,3,4,5" {
				t.Errorf("Expected blank, no-score, and scores 1 to 5 for %s, got %v", field.name, options)
			}
		})
		if doc.Find(`input[name="`+field.name+`"]`).Length() != 0 {
			t.Errorf("Expected no numeric input for %s", field.name)
		}

	}

	response, err = app.Test(mustGetRequest(t, "/search?type=documents&review-score-from=0&review-score-to=0"))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	doc, err = goquery.NewDocumentFromReader(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"review-score-from", "review-score-to"} {
		selected, _ := doc.Find(`select[name="` + name + `"] option[selected]`).Attr("value")
		want := "0"
		if name == "review-score-from" {
			want = ""
		}
		if selected != want {
			t.Errorf("Expected %q selected for %s, got %q", want, name, selected)
		}
	}
}

func TestReviewScoreFilterHiddenWithoutConfiguredInstances(t *testing.T) {
	db := infrastructure.Connect(":memory:", 250)
	app := bootstrapApp(db, &infrastructure.NoEmail{}, loadDirInMemoryFs("testdata/library"), webserver.Config{})

	for _, path := range []string{"/", "/search?type=documents"} {
		response, err := app.Test(mustGetRequest(t, path))
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("Expected status %d for %s, received %d", http.StatusOK, path, response.StatusCode)
		}
		doc, err := goquery.NewDocumentFromReader(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		if doc.Find(`select[name="review-score-from"], select[name="review-score-to"]`).Length() != 0 {
			t.Fatalf("review score filter must be hidden for %s when no review source is configured", path)
		}
	}
}

func TestSearchResultsShowStoredDataSourceScore(t *testing.T) {
	for _, tt := range []struct {
		score float64
		want  string
	}{
		{score: 3.82, want: "3.82"},
		{score: 4.1, want: "4.10"},
		{score: 5, want: "5.00"},
	} {
		t.Run(tt.want, func(t *testing.T) {
			app, _ := newSearchResultsTestApp(t, []index.Document{withBiblioReadsData(t, index.Document{
				ID: "linked.epub", Slug: "linked",
				Metadata: metadata.Metadata{Title: "La Reina Dragon", Format: "EPUB"},

				DataSourceScoreValue: tt.score,
			}, biblioreads.DocumentData{URL: "/book/show/linked", RatingCount: "2,285"}),
			})
			page, err := goquery.NewDocumentFromReader(strings.NewReader(getBody(t, app, "/search?type=documents&search=La")))
			if err != nil {
				t.Fatal(err)
			}
			score := page.Find("#list .list-group-item li").FilterFunction(func(_ int, item *goquery.Selection) bool {
				text := strings.TrimSpace(item.Text())
				return strings.Contains(text, tt.want) && strings.Contains(text, "2,285")
			})
			if score.Length() != 1 || score.Find("i.bi-star-fill").Length() != 1 {
				t.Fatalf("expected generic data-source score and count in search result, got %q", score.Text())
			}
		})
	}
}

func TestSearchResultsSortByDataSourceScore(t *testing.T) {
	app, _ := newSearchResultsTestApp(t, []index.Document{withBiblioReadsData(t, index.Document{
		ID: "linked.epub", Slug: "linked",
		Metadata:             metadata.Metadata{Title: "Linked", Format: "EPUB"},
		DataSourceScoreValue: 3.2,
	}, biblioreads.DocumentData{URL: "/book/show/linked"}), withBiblioReadsData(t, index.Document{
		ID: "unlinked.epub", Slug: "unlinked",
		Metadata:             metadata.Metadata{Title: "Unlinked", Format: "EPUB"},
		DataSourceScoreValue: 4.1,
	}, biblioreads.DocumentData{URL: "/book/show/unlinked"}), withBiblioReadsData(t, index.Document{
		ID: "unmatched.epub", Slug: "unmatched",
		Metadata:             metadata.Metadata{Title: "Unmatched", Format: "EPUB"},
		DataSourceScoreValue: 4.8,
	}, biblioreads.DocumentData{URL: "/book/show/unmatched"}),
	})
	for _, tt := range []struct {
		direction string
		want      []string
	}{
		{direction: "asc", want: []string{"linked", "unlinked", "unmatched"}},
		{direction: "desc", want: []string{"unmatched", "unlinked", "linked"}},
	} {
		t.Run(tt.direction, func(t *testing.T) {
			body := getBody(t, app, "/search?type=documents&sort-by=review-score-"+tt.direction)
			page, err := goquery.NewDocumentFromReader(strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			page.Find("#list .list-group-item h2 a").Each(func(_ int, link *goquery.Selection) {
				href, _ := link.Attr("href")
				got = append(got, strings.TrimPrefix(href, "/documents/"))
			})
			if !slices.Equal(got, tt.want) {
				t.Fatalf("score sort %s: got %v, want %v", tt.direction, got, tt.want)
			}
		})
	}
}

func TestSearchResultsFilterByInclusiveScoreRange(t *testing.T) {
	documents := []index.Document{
		{ID: "unrated.epub", Slug: "unrated", DataSourceScoreValue: 0},
		{ID: "fractional.epub", Slug: "fractional", DataSourceScoreValue: 0.5},
		{ID: "one.epub", Slug: "one", DataSourceScoreValue: 1},
		{ID: "five.epub", Slug: "five", DataSourceScoreValue: 5},
	}
	for i := range documents {
		documents[i].Metadata = metadata.Metadata{Title: documents[i].Slug, Format: "EPUB"}
	}
	app, _ := newSearchResultsTestApp(t, documents)
	for _, tt := range []struct {
		name  string
		query string
		want  []string
	}{
		{name: "default", want: []string{"five", "fractional", "one", "unrated"}},
		{name: "full range", query: "&review-score-from=0&review-score-to=5", want: []string{"five", "fractional", "one", "unrated"}},
		{name: "zero lower bound", query: "&review-score-from=0", want: []string{"five", "fractional", "one", "unrated"}},
		{name: "unrated", query: "&review-score-from=0&review-score-to=0", want: []string{"unrated"}},
		{name: "zero upper bound", query: "&review-score-to=0", want: []string{"unrated"}},
		{name: "positive range", query: "&review-score-from=1&review-score-to=5", want: []string{"five", "one"}},
		{name: "upper bound includes unrated", query: "&review-score-to=1", want: []string{"fractional", "one", "unrated"}},
		{name: "exact score", query: "&review-score-from=1&review-score-to=1", want: []string{"one"}},
		{name: "reversed bounds", query: "&review-score-from=5&review-score-to=1", want: []string{"five", "one"}},
		{name: "legacy unrated", query: "&review-score-from=none", want: []string{"unrated"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			page, err := goquery.NewDocumentFromReader(strings.NewReader(getBody(t, app, "/search?type=documents"+tt.query)))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			page.Find("#list .list-group-item h2 a").Each(func(_ int, link *goquery.Selection) {
				href, _ := link.Attr("href")
				got = append(got, strings.TrimPrefix(href, "/documents/"))
			})
			slices.Sort(got)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSearchResultsShowStoredZeroRatingAsNotScored(t *testing.T) {
	app, _ := newSearchResultsTestApp(t, []index.Document{withBiblioReadsData(t, index.Document{
		ID: "unscored.epub", Slug: "unscored",
		Metadata: metadata.Metadata{Title: "Unscored", Format: "EPUB"},
	}, biblioreads.DocumentData{URL: "/book/show/unscored"}),
	})
	body := getBody(t, app, "/search?type=documents&search=Unscored")
	page, err := goquery.NewDocumentFromReader(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	row := page.Find("#list .list-group-item li").FilterFunction(func(_ int, item *goquery.Selection) bool {
		return strings.TrimSpace(item.Text()) == "Not scored" && item.Find("i.bi-star-fill").Length() == 1
	})
	if row.Length() == 0 || row.Find("a").Length() != 0 {
		t.Fatalf("expected generic zero score to render as Not scored, got %q", row.Text())
	}
}

// TestSimilarDocumentsFullPage checks that navigating to a document's
// /similar route (the "Similar documents" > "See all" link) renders the same
// full search UI as a regular search, scoped to that document, with any
// extra filters in the query string applied - and that the Authors tab,
// which has no "similar to" concept, is hidden while in this mode. The
// scoping lives in the URL path rather than a "similar" query var, so the
// filter form's action is pointed back at that same /similar route (rather
// than the regular /search) to keep filter changes from dropping out of
// "similar to" mode.
func TestSimilarDocumentsFullPage(t *testing.T) {
	db := infrastructure.Connect(":memory:", 250)
	smtpMock := &infrastructure.SMTPMock{}
	appFS := loadDirInMemoryFs("testdata/library")

	app := bootstrapApp(db, smtpMock, appFS, webserver.Config{})

	req, err := http.NewRequest(http.MethodGet, "/documents/john-doe-test-epub/similar?language=en", nil)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err.Error())
	}
	response, err := app.Test(req)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err.Error())
	}
	if response.StatusCode != http.StatusOK {
		t.Errorf("Expected status %d, received %d", http.StatusOK, response.StatusCode)
	}

	doc, err := goquery.NewDocumentFromReader(response.Body)
	if err != nil {
		t.Fatal(err)
	}

	if doc.Find(`input[name="similar"]`).Length() != 0 {
		t.Error("Expected no hidden \"similar\" input: the scoping now lives in the URL path, not a query var")
	}

	// Only the sidebar filter form (#search-filters-form) needs to submit
	// back to the /similar route to keep filter changes in "similar to"
	// mode - the navbar offcanvas form always targets /search regardless.
	sidebarAction, _ := doc.Find(`#search-filters-form`).Attr("action")
	if sidebarAction != "/documents/john-doe-test-epub/similar" {
		t.Errorf("Expected sidebar filter form action to stay on the /similar route so filter changes keep \"similar to\" mode, got %q", sidebarAction)
	}
	if endpoint := doc.Find("#list").AttrOr("hx-get", ""); endpoint != sidebarAction {
		t.Errorf("Expected similar results endpoint %q, got %q", sidebarAction, endpoint)
	}

	if doc.Find(`[data-search-type-tab="authors"]`).Length() != 0 {
		t.Error("Expected the Authors tab to be hidden for a \"similar to\" search")
	}

	if bannerText := doc.Find(".alert-secondary").Text(); !strings.Contains(bannerText, "Test EPUB") {
		t.Errorf("Expected a banner naming the reference document, got %q", bannerText)
	}

	// The free-text search box has no effect on a "similar to" search (Search's
	// SimilarTo branch never calls composeQuery), so it should be hidden rather
	// than left present but silently ignoring whatever the user types into it.
	if doc.Find(`#sidebar-search, #searchbox-offcanvas`).Length() != 0 {
		t.Error("Expected the free-text search box to be hidden for a \"similar to\" search")
	}
}

// TestSimilarDocumentsWidgetVsFilterUpdate checks that /documents/:slug/similar
// tells apart its two htmx callers - the detail page's small preview widget
// (?widget=1, loaded on page load) and the full similar-to search page's own
// filter sidebar (which htmx-updates the same URL, without that query var,
// whenever a filter changes) - despite both being htmx requests. Regression
// test for the two being conflated by keying routing off the hx-request
// header alone, which made filter changes on the full page incorrectly hit
// the small widget instead of the filtered results fragment.
func TestSimilarDocumentsWidgetVsFilterUpdate(t *testing.T) {
	db := infrastructure.Connect(":memory:", 250)
	smtpMock := &infrastructure.SMTPMock{}
	appFS := loadDirInMemoryFs("testdata/library")

	app := bootstrapApp(db, smtpMock, appFS, webserver.Config{})

	widgetReq, err := http.NewRequest(http.MethodGet, "/documents/john-doe-test-epub/similar?widget=1", nil)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err.Error())
	}
	widgetReq.Header.Set("hx-request", "true")
	widgetResponse, err := app.Test(widgetReq)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err.Error())
	}
	if widgetResponse.StatusCode != http.StatusOK {
		t.Errorf("Expected status %d, received %d", http.StatusOK, widgetResponse.StatusCode)
	}
	widgetDoc, err := goquery.NewDocumentFromReader(widgetResponse.Body)
	if err != nil {
		t.Fatal(err)
	}
	if widgetDoc.Find("#list-fragment-body").Length() != 0 {
		t.Error("Expected the widget response not to contain the full search results fragment")
	}

	filterReq, err := http.NewRequest(http.MethodGet, "/documents/john-doe-test-epub/similar?language=en", nil)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err.Error())
	}
	filterReq.Header.Set("hx-request", "true")
	filterResponse, err := app.Test(filterReq)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err.Error())
	}
	if filterResponse.StatusCode != http.StatusOK {
		t.Errorf("Expected status %d, received %d", http.StatusOK, filterResponse.StatusCode)
	}
	filterDoc, err := goquery.NewDocumentFromReader(filterResponse.Body)
	if err != nil {
		t.Fatal(err)
	}
	if filterDoc.Find("#list-fragment-body").Length() == 0 {
		t.Error("Expected the filter-sidebar htmx update to return the full search results fragment, not the widget")
	}
}

// TestSearchKeepsSearchBoxForRegularSearch is a companion to
// TestSearchSimilarToPreservesFilterAcrossReload, checking that the free-text
// search box (hidden for "similar to" searches, since it has no effect there)
// is still shown for a regular search.
func TestSearchKeepsSearchBoxForRegularSearch(t *testing.T) {
	db := infrastructure.Connect(":memory:", 250)
	smtpMock := &infrastructure.SMTPMock{}
	appFS := loadDirInMemoryFs("testdata/library")

	app := bootstrapApp(db, smtpMock, appFS, webserver.Config{})

	req, err := http.NewRequest(http.MethodGet, "/search?type=documents&search=john", nil)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err.Error())
	}
	response, err := app.Test(req)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err.Error())
	}
	if response.StatusCode != http.StatusOK {
		t.Errorf("Expected status %d, received %d", http.StatusOK, response.StatusCode)
	}

	doc, err := goquery.NewDocumentFromReader(response.Body)
	if err != nil {
		t.Fatal(err)
	}

	if doc.Find(`#sidebar-search, #searchbox-offcanvas`).Length() == 0 {
		t.Error("Expected the free-text search box to be present for a regular search")
	}
}

func TestSearch(t *testing.T) {
	db := infrastructure.Connect(":memory:", 250)
	smtpMock := &infrastructure.SMTPMock{}
	appFS := loadDirInMemoryFs("testdata/library")

	app := bootstrapApp(db, smtpMock, appFS, webserver.Config{})

	var cases = []struct {
		name            string
		url             string
		expectedResults int
	}{
		{"Search for documents with no metadata", "/documents?search=empty", 2},
		{"Search for documents with metadata", "/documents?search=john+doe", 4},
		{"Search for documents with metadata using partial author name and title", "/documents?search=cervantes+quijote", 3},
		{"Search for authors", "/authors/john-doe", 4},
	}

	for _, tcase := range cases {
		t.Run(tcase.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, tcase.url, nil)
			if err != nil {
				t.Fatalf("Unexpected error: %v", err.Error())
			}
			response, err := app.Test(req)
			if err != nil {
				t.Fatalf("Unexpected error: %v", err.Error())
			}
			if expectedStatus := http.StatusOK; response.StatusCode != expectedStatus {
				t.Errorf("Expected status %d, received %d", expectedStatus, response.StatusCode)
			}

			doc, err := goquery.NewDocumentFromReader(response.Body)
			if err != nil {
				t.Fatal(err)
			}

			if actualResults := doc.Find("#list .list-group-item").Length(); actualResults != tcase.expectedResults {
				t.Errorf("Expected %d results, got %d", tcase.expectedResults, actualResults)
			}
		})
	}
}

func assertDocumentResults(app *fiber.App, t *testing.T, search string, expectedResults int) {
	t.Helper()

	req, err := http.NewRequest(http.MethodGet, "/documents?search="+search, nil)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err.Error())
	}
	response, err := app.Test(req)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err.Error())
	}
	if expectedStatus := http.StatusOK; response.StatusCode != expectedStatus {
		t.Errorf("Expected status %d, received %d", expectedStatus, response.StatusCode)
	}

	doc, err := goquery.NewDocumentFromReader(response.Body)
	if err != nil {
		t.Fatal(err)
	}

	if actualResults := doc.Find("#list .list-group-item").Length(); actualResults != expectedResults {
		t.Errorf("Expected %d results, got %d", expectedResults, actualResults)
	}
}

func assertAuthorSearchResults(app *fiber.App, t *testing.T, name string, expectedResults int) {
	t.Helper()

	req, err := http.NewRequest(http.MethodGet, "/authors?name="+name, nil)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err.Error())
	}
	response, err := app.Test(req)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err.Error())
	}
	if expectedStatus := http.StatusOK; response.StatusCode != expectedStatus {
		t.Errorf("Expected status %d, received %d", expectedStatus, response.StatusCode)
	}

	doc, err := goquery.NewDocumentFromReader(response.Body)
	if err != nil {
		t.Fatal(err)
	}

	if actualResults := doc.Find("#list .list-group-item").Length(); actualResults != expectedResults {
		t.Errorf("Expected %d author results, got %d", expectedResults, actualResults)
	}
}

func documentSearchFirstSlug(app *fiber.App, t *testing.T, search string) string {
	t.Helper()

	req, err := http.NewRequest(http.MethodGet, "/documents?search="+search, nil)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err.Error())
	}
	response, err := app.Test(req)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err.Error())
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("Expected status %d, received %d", http.StatusOK, response.StatusCode)
	}

	doc, err := goquery.NewDocumentFromReader(response.Body)
	if err != nil {
		t.Fatal(err)
	}

	href, ok := doc.Find("#list .list-group-item a").First().Attr("href")
	if !ok {
		t.Fatalf("Expected a document link for search %q", search)
	}

	return strings.TrimPrefix(href, "/documents/")
}

func assertAuthorDocuments(app *fiber.App, t *testing.T, authorSlug string, expectedResults int) {
	t.Helper()

	req, err := http.NewRequest(http.MethodGet, "/authors/"+authorSlug, nil)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err.Error())
	}
	response, err := app.Test(req)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err.Error())
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("Expected status %d, received %d", http.StatusOK, response.StatusCode)
	}

	doc, err := goquery.NewDocumentFromReader(response.Body)
	if err != nil {
		t.Fatal(err)
	}

	if actualResults := doc.Find("#list .list-group-item").Length(); actualResults != expectedResults {
		t.Errorf("Expected %d documents for author %q, got %d", expectedResults, authorSlug, actualResults)
	}
}
