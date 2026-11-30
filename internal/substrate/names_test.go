package substrate

import "testing"

func TestValidName(t *testing.T) {
	for name, want := range map[string]bool{
		"a": true, "web-frontend": true, "0abc": true, "a-1": true,
		"": false, "-a": false, "a-": false, "A": false, "a_b": false, "a.b": false, "a/b": false, "é": false,
		"a23456789012345678901234567890123456789012345678901234567890123":  true,
		"a234567890123456789012345678901234567890123456789012345678901234": false,
	} {
		if got := ValidName(name); got != want {
			t.Errorf("ValidName(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestParseRef(t *testing.T) {
	for _, tc := range []struct {
		in, def string
		want    Ref
		err     string
	}{
		{"web", "support", Ref{"support", "web"}, ""},
		{"research/web", "support", Ref{"research", "web"}, ""},
		{"web", "", Ref{}, `malformed reference "web" (expected <name> or <atespace>/<name>)`},
		{"a/b/c", "support", Ref{}, `malformed reference "a/b/c" (expected <name> or <atespace>/<name>)`},
		{"/web", "support", Ref{}, `malformed reference "/web" (expected <name> or <atespace>/<name>)`},
		{"Web", "support", Ref{}, `malformed reference "Web" (expected <name> or <atespace>/<name>)`},
	} {
		got, err := ParseRef(tc.in, tc.def)
		switch {
		case tc.err != "" && (err == nil || err.Error() != tc.err):
			t.Errorf("ParseRef(%q, %q) err = %v, want %q", tc.in, tc.def, err, tc.err)
		case tc.err == "" && (err != nil || got != tc.want):
			t.Errorf("ParseRef(%q, %q) = %v, %v; want %v", tc.in, tc.def, got, err, tc.want)
		}
	}
}

func TestNameProblem(t *testing.T) {
	if p := NameProblem("actor name", ""); p != "actor name is required" {
		t.Errorf("empty: %q", p)
	}
	if p := NameProblem("actor name", "Foo"); p == "" {
		t.Error("Foo accepted")
	}
	if p := NameProblem("actor name", "foo"); p != "" {
		t.Errorf("foo: %q", p)
	}
}
