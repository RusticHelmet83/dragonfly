package biome_test

import (
	"slices"
	"testing"

	"github.com/df-mc/dragonfly/server/world"
	_ "github.com/df-mc/dragonfly/server/world/biome"
)

func TestBiomeDefinitionsNamespaced(t *testing.T) {
	definitions, stringList := world.BiomeDefinitions()

	var names []string
	for _, d := range definitions {
		names = append(names, stringList[d.NameIndex])
		tags, _ := d.Tags.Value()
		for _, tag := range tags {
			if s := stringList[tag]; s == "minecraft:jungle" {
				t.Fatalf("tag was namespaced: %q", s)
			}
		}
	}
	if !slices.Contains(names, "minecraft:jungle") || slices.Contains(names, "jungle") {
		t.Fatalf("biome names are not namespaced: %v", names)
	}
}
