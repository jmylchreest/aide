//go:build indicis_backend

package store

import "testing"

func TestStructuredTitleRanking(t *testing.T) {
	for _, domain := range []string{"findings", "survey"} {
		t.Run(domain, func(t *testing.T) {
			idx := openTestIndicisDomain(t, t.TempDir(), domain)
			docs := []domainDocument{
				{ID: "a", Fields: map[string]string{"title": "routing"}},
				{ID: "b", Fields: map[string]string{"title": "routing error regression"}},
				{ID: "c", Fields: map[string]string{"title": "Routing Error"}},
			}
			if err := idx.Apply(docs, nil); err != nil {
				t.Fatal(err)
			}
			checkDomainHits(t, idx, domainQuery{Text: "ROUTING ERROR"}, "c", "b", "a")
			checkDomainHits(t, idx, domainQuery{Text: "routing error", Limit: 1, Offset: 1}, "b")
			// An explicit OR still rewards the best individual word match.
			checkDomainHits(t, idx, domainQuery{Text: "routing OR error", Limit: 1}, "a")
			if domain == "survey" {
				exact := domainDocument{ID: "d", Fields: map[string]string{"name": "Routing Error", "title": "other"}}
				if err := idx.Apply([]domainDocument{exact}, nil); err != nil {
					t.Fatal(err)
				}
				checkDomainHits(t, idx, domainQuery{Text: "routing error", Limit: 1}, "d")
			}
		})
	}
}

func TestStructuredSurveyNameRanking(t *testing.T) {
	idx := openTestIndicisDomain(t, t.TempDir(), "survey")
	docs := []domainDocument{
		{ID: "a", Fields: map[string]string{"name": "reporting"}},
		{ID: "b", Fields: map[string]string{"title": "A port mapping"}},
		{ID: "c", Fields: map[string]string{"name": "portal"}},
		{ID: "d", Fields: map[string]string{"name": "port"}},
	}
	if err := idx.Apply(docs, nil); err != nil {
		t.Fatal(err)
	}
	checkDomainHits(t, idx, domainQuery{Text: "Port"}, "d", "c", "b", "a")
}
