package kit

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

func TestReadmeListsTheSchema(t *testing.T) {
	raw, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	readme := string(raw)
	var want []string
	for _, m := range Metrics {
		want = append(want, m.Name)
		if !strings.Contains(readme, "| `"+m.Name+"` |") {
			t.Errorf("README has no table row for %s", m.Name)
		}
	}
	seen := map[string]bool{}
	for _, name := range regexp.MustCompile("`(llm_[a-z_]+)`").FindAllStringSubmatch(readme, -1) {
		seen[name[1]] = true
	}
	for name := range seen {
		i := sort.SearchStrings(sortedCopy(want), name)
		if i >= len(want) || sortedCopy(want)[i] != name {
			t.Errorf("README names %s, which is not in the schema", name)
		}
	}
}

func sortedCopy(s []string) []string {
	c := append([]string{}, s...)
	sort.Strings(c)
	return c
}
