package search

import (
	"log"
	"strconv"

	"github.com/gofiber/fiber/v3"
	"github.com/rickb777/date/v2"
	"github.com/svera/coreander/v5/internal/datasource/model"
	"github.com/svera/coreander/v5/internal/index"
)

// ParseDocumentSearchQuery reads document search/filter query params (search,
// language, subjects, similar, sort-by, pub-date-from/to, size and legacy
// reading-time/pages ranges, review score, illustrated-only) into SearchFields.
func ParseDocumentSearchQuery(c fiber.Ctx, wordsPerMinute float64) (index.SearchFields, error) {
	searchFields := index.SearchFields{
		Keywords:            c.Query("search"),
		Language:            c.Query("language"),
		Subjects:            c.Query("subjects"),
		SimilarTo:           similarToSlug(c),
		SortBy:              parseDocumentSortBy(c),
		EstReadTimeFrom:     fiber.Query[float64](c, "est-read-time-from", 0),
		EstReadTimeTo:       fiber.Query[float64](c, "est-read-time-to", 0),
		WordsPerMinute:      wordsPerMinute,
		PagesFrom:           fiber.Query[float64](c, "pages-from", 0),
		PagesTo:             fiber.Query[float64](c, "pages-to", 0),
		DataSourceScoreFrom: fiber.Query[float64](c, "review-score-from", 0),
		DataSourceScoreTo:   new(fiber.Query[float64](c, "review-score-to", 5)),
		IllustratedOnly:     c.Query("illustrated-only") == "on" || c.Query("illustrated-only") == "1",
	}
	switch c.Query("size-type") {
	case "":
	case "reading-time":
		searchFields.EstReadTimeFrom = fiber.Query[float64](c, "size-from", 0)
		searchFields.EstReadTimeTo = fiber.Query[float64](c, "size-to", 0)
		searchFields.PagesFrom, searchFields.PagesTo = 0, 0
	case "pages":
		searchFields.PagesFrom = fiber.Query[float64](c, "size-from", 0)
		searchFields.PagesTo = fiber.Query[float64](c, "size-to", 0)
		searchFields.EstReadTimeFrom, searchFields.EstReadTimeTo = 0, 0
	default:
		return searchFields, fiber.NewError(fiber.StatusBadRequest, "invalid size type")
	}
	// Preserve existing links using the former no-score query value.
	if c.Query("review-score-from") == "none" || c.Query("review-score-to") == "none" {
		searchFields.DataSourceScoreFrom = 0
		searchFields.DataSourceScoreTo = new(0.0)
	}

	if c.Query("pub-date-from") != "" {
		pubDateFrom, err := date.ParseISO(c.Query("pub-date-from"))
		if err != nil {
			return searchFields, err
		}
		searchFields.PubDateFrom = pubDateFrom
	}

	if c.Query("pub-date-to") != "" {
		pubDateTo, err := date.ParseISO(c.Query("pub-date-to"))
		if err != nil {
			return searchFields, err
		}
		searchFields.PubDateTo = pubDateTo
	}

	if searchFields.PubDateTo != 0 && searchFields.PubDateFrom > searchFields.PubDateTo {
		searchFields.PubDateFrom, searchFields.PubDateTo = searchFields.PubDateTo, searchFields.PubDateFrom
	}

	if searchFields.EstReadTimeTo != 0 && searchFields.EstReadTimeFrom > searchFields.EstReadTimeTo {
		searchFields.EstReadTimeFrom, searchFields.EstReadTimeTo = searchFields.EstReadTimeTo, searchFields.EstReadTimeFrom
	}

	if searchFields.PagesTo != 0 && searchFields.PagesFrom > searchFields.PagesTo {
		searchFields.PagesFrom, searchFields.PagesTo = searchFields.PagesTo, searchFields.PagesFrom
	}

	if searchFields.DataSourceScoreFrom > *searchFields.DataSourceScoreTo {
		searchFields.DataSourceScoreFrom, *searchFields.DataSourceScoreTo = *searchFields.DataSourceScoreTo, searchFields.DataSourceScoreFrom
	}

	return searchFields, nil
}

func parseAuthorSearchQuery(c fiber.Ctx) (index.AuthorSearchFields, error) {
	name := c.Query("name")
	if name == "" {
		name = c.Query("search")
	}

	searchFields := index.AuthorSearchFields{
		Name:   name,
		SortBy: parseAuthorSortBy(c),
	}

	if gender, ok := parseGenderQuery(c.Query("gender")); ok {
		searchFields.Gender = &gender
	}

	if c.Query("birthdate-from") != "" {
		birthDateFrom, err := date.ParseISO(c.Query("birthdate-from"))
		if err != nil {
			return searchFields, err
		}
		searchFields.BirthDateFrom = birthDateFrom
	}

	if c.Query("birthdate-to") != "" {
		birthDateTo, err := date.ParseISO(c.Query("birthdate-to"))
		if err != nil {
			return searchFields, err
		}
		searchFields.BirthDateTo = birthDateTo
	}

	if c.Query("deathdate-from") != "" {
		deathDateFrom, err := date.ParseISO(c.Query("deathdate-from"))
		if err != nil {
			return searchFields, err
		}
		searchFields.DeathDateFrom = deathDateFrom
	}

	if c.Query("deathdate-to") != "" {
		deathDateTo, err := date.ParseISO(c.Query("deathdate-to"))
		if err != nil {
			return searchFields, err
		}
		searchFields.DeathDateTo = deathDateTo
	}

	if searchFields.BirthDateFrom != 0 && searchFields.BirthDateTo != 0 && searchFields.BirthDateFrom > searchFields.BirthDateTo {
		searchFields.BirthDateFrom, searchFields.BirthDateTo = searchFields.BirthDateTo, searchFields.BirthDateFrom
	}
	if searchFields.DeathDateFrom != 0 && searchFields.DeathDateTo != 0 && searchFields.DeathDateFrom > searchFields.DeathDateTo {
		searchFields.DeathDateFrom, searchFields.DeathDateTo = searchFields.DeathDateTo, searchFields.DeathDateFrom
	}

	return searchFields, nil
}

func parseGenderQuery(value string) (float64, bool) {
	switch value {
	case "male":
		return model.GenderMale, true
	case "female":
		return model.GenderFemale, true
	case "intersex":
		return model.GenderIntersex, true
	case "transgender-female":
		return model.GenderTransgenderFemale, true
	case "transgender-male":
		return model.GenderTransgenderMale, true
	case "unknown":
		return model.GenderUnknown, true
	default:
		return 0, false
	}
}

func parseDocumentSortBy(c fiber.Ctx) []string {
	if c.Query("sort-by") != "" {
		switch c.Query("sort-by") {
		case "pub-date-older-first":
			return []string{"Publication.Date"}
		case "pub-date-newer-first":
			return []string{"-Publication.Date"}
		case "est-read-time-shorter-first":
			return []string{"Words"}
		case "est-read-time-longer-first":
			return []string{"-Words"}
		case "review-score-asc":
			return []string{index.DataSourceScoreValueSortField}
		case "review-score-desc":
			return []string{"-" + index.DataSourceScoreValueSortField}
		}
	}
	return index.DefaultDocumentSortBy
}

func parseAuthorSortBy(c fiber.Ctx) []string {
	switch c.Query("sort-by") {
	case "name-z-a":
		return []string{"-Slug"}
	case "birth-older-first":
		return []string{"DateOfBirth.Date"}
	case "birth-newer-first":
		return []string{"-DateOfBirth.Date"}
	case "death-older-first":
		return []string{"DateOfDeath.Date"}
	case "death-newer-first":
		return []string{"-DateOfDeath.Date"}
	case "documents-more-first":
		return []string{"-DocumentCount"}
	case "documents-fewer-first":
		return []string{"DocumentCount"}
	default:
		return []string{"Slug"}
	}
}

// similarToSlug returns the document slug a "similar to" search is scoped
// to. There's no query-string equivalent - the only entry point is the
// /documents/:slug/similar route, which stashes the slug in Locals before
// delegating here (see routes.go), keeping the URL path-based rather than
// exposing it as a "similar" query var.
func similarToSlug(c fiber.Ctx) string {
	slug, _ := c.Locals("SimilarToSlug").(string)
	return slug
}

func searchTypeFromContext(c fiber.Ctx) string {
	if val, ok := c.Locals("SearchType").(string); ok && val != "" {
		return val
	}
	if t := c.Query("type"); t == TypeAuthors {
		return TypeAuthors
	}
	return TypeDocuments
}

func parsePage(c fiber.Ctx) int {
	page, err := strconv.Atoi(c.Query("page"))
	if err != nil {
		return 1
	}
	return page
}

// Subjects returns all subjects from the index grouped by slug, as JSON.
func (s *Controller) Subjects(c fiber.Ctx) error {
	bySlug, err := s.idx.Subjects()
	if err != nil {
		log.Println(err)
		return fiber.ErrInternalServerError
	}
	// Same-origin, session-independent data that only changes on reindex: safe to
	// cache briefly so the preload hint and the sidebar/offcanvas filter instances
	// (which each fetch this on page load) don't issue redundant requests.
	c.Set("Cache-Control", "public, max-age=300")
	return c.JSON(bySlug)
}
