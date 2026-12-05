package datadogintegration

import "testing"

func TestMatchByServiceName(t *testing.T) {
	repos := []repoCandidate{
		{id: 1, name: "ProdWatch", fullName: "shrijith/ProdWatch"},
		{id: 2, name: "SearchSync", fullName: "shrijith/SearchSync"},
		{id: 3, name: "api", fullName: "acme/api"},
	}

	cases := []struct {
		service string
		wantID  int64
		wantOK  bool
	}{
		{"prodwatch-auth", 1, true},
		{"prodwatch", 1, true},
		{"prodwatch_worker", 1, true},
		{"PRODWATCH-cache", 1, true},
		{"searchsync", 2, true},
		{"api-gateway", 3, true},
		// A short repo name must not match a service that merely ends in it.
		{"billing-api", 0, false},
		{"unrelated-service", 0, false},
	}

	for _, c := range cases {
		repo, ok := matchByServiceName(c.service, repos)
		if ok != c.wantOK {
			t.Errorf("matchByServiceName(%q) matched=%v, want %v", c.service, ok, c.wantOK)
			continue
		}
		if ok && repo.id != c.wantID {
			t.Errorf("matchByServiceName(%q) repo=%d, want %d", c.service, repo.id, c.wantID)
		}
	}
}

func TestMatchByServiceNameUsesFullNameLastSegment(t *testing.T) {
	repos := []repoCandidate{{id: 9, name: "service-frontend", fullName: "acme/ProdWatch"}}
	repo, ok := matchByServiceName("prodwatch-auth", repos)
	if !ok || repo.id != 9 {
		t.Fatalf("expected full-name last segment to match, got repo=%v ok=%v", repo, ok)
	}
}

func TestRepoNameAliases(t *testing.T) {
	aliases := repoNameAliases(repoCandidate{name: "ProdWatch", fullName: "shrijith/ProdWatch"})
	want := map[string]bool{"prodwatch": true}
	for _, alias := range aliases {
		if !want[alias] {
			t.Errorf("unexpected alias %q", alias)
		}
		delete(want, alias)
	}
	if len(want) != 0 {
		t.Errorf("missing aliases: %v", want)
	}
}
