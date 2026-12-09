package models

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestCWEListFlexibleParsing(t *testing.T) {
	cases := map[string][]int{
		`"CWE-89"`:              {89},
		`"cwe-79"`:              {79},
		`89`:                    {89},
		`"89"`:                  {89},
		`["CWE-89","CWE-20"]`:   {89, 20},
		`["CWE-89", "junk", 5]`: {89, 5},
		`null`:                  nil,
		`"not a cwe"`:           nil,
		`0`:                     nil,
		`{"a":1}`:               nil,
	}
	for in, want := range cases {
		var l CWEList
		if err := json.Unmarshal([]byte(in), &l); err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if !reflect.DeepEqual([]int(l), want) {
			t.Errorf("%s: got %v want %v", in, []int(l), want)
		}
	}
}
