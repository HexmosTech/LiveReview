package securitystandards

import "testing"

func TestEmbeddedCatalogValid(t *testing.T) {
	f, err := LoadEmbeddedCatalog()
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Standards) == 0 {
		t.Fatal("empty catalog")
	}
}

// has reports whether standard slug's control ref maps cwe with basis.
func has(f *CatalogFile, slug, ref string, cwe int, basis string) bool {
	for _, s := range f.Standards {
		if s.Slug != slug {
			continue
		}
		for _, c := range s.Controls {
			if c.Ref != ref {
				continue
			}
			for _, m := range c.Mappings {
				if m.CWE == cwe && m.Basis == basis {
					return true
				}
			}
		}
	}
	return false
}

func TestCatalogSpotChecks(t *testing.T) {
	f, err := LoadEmbeddedCatalog()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		slug, ref string
		cwe       int
		basis     string
	}{
		{"owasp-top10-2021", "A03:2021", 89, BasisOfficial},  // SQL injection
		{"owasp-top10-2021", "A03:2021", 79, BasisOfficial},  // XSS
		{"owasp-top10-2021", "A10:2021", 918, BasisOfficial}, // SSRF
		{"cwe-top25-2025", "CWE-89", 89, BasisOfficial},
		{"pci-dss-v4.0.1", "6.2.4", 89, BasisDerived},
		{"pci-dss-v4.0.1", "6.2.4", 787, BasisDerived},
		{"nist-sp-800-53-r5", "SI-10", 89, BasisDerived},
	}
	for _, c := range cases {
		if !has(f, c.slug, c.ref, c.cwe, c.basis) {
			t.Errorf("%s %s missing CWE-%d (%s)", c.slug, c.ref, c.cwe, c.basis)
		}
	}
	// Derived standards must never claim official basis.
	for _, s := range f.Standards {
		switch s.Slug {
		case "pci-dss-v4.0.1", "nist-ssdf-1.1", "nist-sp-800-53-r5", "iso-iec-27001-2022":
			for _, c := range s.Controls {
				for _, m := range c.Mappings {
					if m.Basis != BasisDerived {
						t.Errorf("%s %s CWE-%d must be derived", s.Slug, c.Ref, m.CWE)
					}
				}
			}
		}
	}
}
