package registry

import "testing"

// The spec must cover every command, and its extra tables must not name a
// command that no longer exists.
func TestOpenAPICoversRegistry(t *testing.T) {
	doc := OpenAPI("http://localhost:8080")
	paths := doc["paths"].(map[string]map[string]any)
	names := map[string]bool{}
	for _, c := range Commands {
		names[c.Name] = true
		op, ok := paths[OpenAPIPath(c.Path)]
		if !ok || op[lower(c.Method)] == nil {
			t.Errorf("%s (%s %s) missing from the spec", c.Name, c.Method, c.Path)
		}
	}
	for n := range Bodies {
		if !names[n] {
			t.Errorf("Bodies has %q, which is not a command", n)
		}
	}
	for n := range Queries {
		if !names[n] {
			t.Errorf("Queries has %q, which is not a command", n)
		}
	}
}

func lower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}
