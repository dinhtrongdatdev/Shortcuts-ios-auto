package parser_test

import (
	"os"
	"testing"

	"music-orchestrator-be/internal/parser"
)

// The shipped sample files must keep parsing as the format grows.
func TestSampleDataParses(t *testing.T) {
	for format, path := range map[string]string{
		"txt": "../../../sample_data/catalog.txt",
		"xml": "../../../sample_data/catalog.xml",
	} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		items, err := parser.ParseCatalog(format, raw)
		if err != nil || len(items) == 0 {
			t.Fatalf("%s: %v (%d items)", path, err, len(items))
		}
		for _, it := range items {
			r := it.Rule
			if r.MinTracks < 1 || r.MaxTracks < r.MinTracks || r.FullListenProb == nil || r.AssistivePlay == nil {
				t.Fatalf("%s: item %s not normalized: %+v", path, it.ID, r)
			}
		}
	}
}
