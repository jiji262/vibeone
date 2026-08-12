package overlay

import "fmt"

const (
	tomlMaxDepth    = 64
	tomlMaxKeyParts = 64
	tomlMaxNodes    = 100000
)

type tomlParseBudget struct {
	depth int
	nodes int
}

func newTOMLParseBudget() *tomlParseBudget {
	return &tomlParseBudget{}
}

func (b *tomlParseBudget) enter() error {
	if b.depth == tomlMaxDepth {
		return fmt.Errorf("TOML nesting exceeds %d", tomlMaxDepth)
	}
	b.depth++
	return nil
}

func (b *tomlParseBudget) leave() {
	b.depth--
}

func (b *tomlParseBudget) addNodes(count int) error {
	if count < 0 || b.nodes > tomlMaxNodes-count {
		return fmt.Errorf("TOML nodes exceed %d", tomlMaxNodes)
	}
	b.nodes += count
	return nil
}
