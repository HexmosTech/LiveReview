package securitystandards

import "testing"

func TestResolvePrecedence(t *testing.T) {
	std := []Standard{
		{ID: 1, Slug: "a"}, {ID: 2, Slug: "b"}, {ID: 3, Slug: "c"}, {ID: 4, Slug: "d"},
	}
	got := resolve(layers{
		standards: std,
		instance:  map[string]bool{"a": true, "b": true, "c": false},
		org:       map[int64]bool{2: false, 4: true},
		repo:      map[int64]string{1: ModeDisabled, 2: ModeEnabled, 3: ModeInherit, 4: ModeInherit},
	})

	want := map[int64]struct {
		on  bool
		src string
	}{
		1: {false, SourceRepo},     // instance on, repo disables
		2: {true, SourceRepo},      // org off, repo enables
		3: {false, SourceInstance}, // inherit -> instance default (off)
		4: {true, SourceOrg},       // inherit -> org on, no instance default
	}
	for _, e := range got {
		w := want[e.Standard.ID]
		if e.Enabled != w.on || e.Source != w.src {
			t.Errorf("standard %d: got enabled=%v source=%s, want enabled=%v source=%s",
				e.Standard.ID, e.Enabled, e.Source, w.on, w.src)
		}
	}
}

func TestResolveNoLayersMeansOff(t *testing.T) {
	got := resolve(layers{
		standards: []Standard{{ID: 1, Slug: "a"}},
		instance:  map[string]bool{},
		org:       map[int64]bool{},
		repo:      map[int64]string{},
	})
	if len(got) != 1 || got[0].Enabled || got[0].Source != SourceNone {
		t.Fatalf("expected off/none, got %+v", got)
	}
	if len(EnabledOnly(got)) != 0 {
		t.Fatal("EnabledOnly should be empty")
	}
}
