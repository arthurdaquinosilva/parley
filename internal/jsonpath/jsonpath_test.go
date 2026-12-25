package jsonpath

import "testing"

const doc = `{"id": 9007199254740993, "items": [{"id": 1, "a b": "x"}, {"id": 2}], "s": "é!", "n": null, "x]y": true}`

func TestGet(t *testing.T) {
	v, err := Decode([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"$.id": "9007199254740993", "id": "9007199254740993", "$.items[0].id": "1", "$.items[-1]": `{"id":2}`, "$['items'][0]['a b']": "x",
		"$.items.length()": "2", "$.s.length()": "2", "$.n": "null", `$["x]y"]`: "true", "$.s": "é!",
	} {
		p, err := Parse(path)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		got, err := p.Get(v)
		if err != nil || Text(got) != want {
			t.Errorf("%s: %v %v", path, got, err)
		}
	}
	for path, want := range map[string]string{
		"$.nope": `$ has no "nope"`, "$.items[5]": "$.items has 2 items, so there is no [5]", "$.id.x": "$.id is a number, not an object",
		"$.s[0]": "$.s is a string, not a list", "$.n.length()": "$.n is null, and has no length",
	} {
		p, err := Parse(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Get(v); err == nil || err.Error() != want {
			t.Errorf("%s: %v", path, err)
		}
	}
	for _, bad := range []string{"$.a[", "$..a", "$.*", "$[*]", "$.length().a", "$[?(@.a)]", "$[a]"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%s: no error", bad)
		}
	}
}

func FuzzPath(f *testing.F) {
	f.Add("$.items[0]['a b'].length()", doc)
	f.Fuzz(func(t *testing.T, path, doc string) {
		p, err := Parse(path)
		if err != nil {
			return
		}
		if again, err := Parse(p.String()); err != nil || again.String() != p.String() {
			t.Fatalf("%q as %q: %v", path, p.String(), err)
		}
		if v, err := Decode([]byte(doc)); err == nil {
			if x, err := p.Get(v); err == nil {
				_ = Text(x)
			}
		}
	})
}
