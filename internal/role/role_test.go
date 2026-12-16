// SPDX-License-Identifier: AGPL-3.0-only

package role

import "testing"

func TestAtLeast(t *testing.T) {
	cases := []struct {
		r, min Role
		want   bool
	}{
		{Owner, Viewer, true}, {Owner, Owner, true}, {Maintainer, Owner, false},
		{Viewer, Maintainer, false}, {Maintainer, Maintainer, true}, {Role("admin"), Viewer, false},
	}
	for _, c := range cases {
		if got := c.r.AtLeast(c.min); got != c.want {
			t.Errorf("%s.AtLeast(%s) = %v", c.r, c.min, got)
		}
	}
}

func TestParseAndMin(t *testing.T) {
	if _, err := Parse("admin"); err == nil {
		t.Fatal("admin is not a liftoss role")
	}
	if r, err := Parse("owner"); err != nil || r != Owner {
		t.Fatal(r, err)
	}
	if Min(Owner, Viewer) != Viewer || Min(Maintainer, Owner) != Maintainer {
		t.Fatal("Min")
	}
}
