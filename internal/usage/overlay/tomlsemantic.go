package overlay

import "fmt"

type tomlNodeKind uint8

const (
	tomlUnset tomlNodeKind = iota
	tomlScalar
	tomlImplicitTable
	tomlExplicitTable
	tomlDottedTable
	tomlArrayTable
)

type tomlNode struct {
	kind     tomlNodeKind
	children map[string]*tomlNode
	entries  []*tomlNode
}

type tomlSemantic struct {
	root    *tomlNode
	current *tomlNode
	budget  *tomlParseBudget
}

func newTOMLSemantic() *tomlSemantic {
	return newTOMLSemanticWithBudget(newTOMLParseBudget())
}

func newTOMLSemanticWithBudget(budget *tomlParseBudget) *tomlSemantic {
	root := newTOMLNode(tomlExplicitTable)
	return &tomlSemantic{root: root, current: root, budget: budget}
}

func newTOMLNode(kind tomlNodeKind) *tomlNode {
	return &tomlNode{kind: kind, children: map[string]*tomlNode{}}
}

func (s *tomlSemantic) openHeader(parts []string, array bool) error {
	current := s.root
	for index, part := range parts {
		current = latestTOMLArrayEntry(current)
		child, err := s.child(current, part)
		if err != nil {
			return err
		}
		if index < len(parts)-1 {
			if err := makeTOMLHeaderPrefix(child, part); err != nil {
				return err
			}
			current = child
			continue
		}
		opened, err := s.openHeaderTarget(child, part, array)
		if err != nil {
			return err
		}
		s.current = opened
	}
	return nil
}

func (s *tomlSemantic) assign(parts []string) error {
	return s.assignPath(s.current, parts)
}

func (s *tomlSemantic) assignPath(current *tomlNode, parts []string) error {
	for index, part := range parts {
		child, err := s.child(current, part)
		if err != nil {
			return err
		}
		if index == len(parts)-1 {
			if child.kind != tomlUnset {
				return fmt.Errorf("duplicate or conflicting key %q", part)
			}
			child.kind = tomlScalar
			return nil
		}
		if child.kind == tomlUnset {
			child.kind = tomlDottedTable
		} else if child.kind != tomlDottedTable {
			return fmt.Errorf("dotted key conflicts at %q", part)
		}
		current = child
	}
	return fmt.Errorf("empty assignment key")
}

func (s *tomlSemantic) child(parent *tomlNode, part string) (*tomlNode, error) {
	if child := parent.children[part]; child != nil {
		return child, nil
	}
	if err := s.budget.addNodes(1); err != nil {
		return nil, err
	}
	child := newTOMLNode(tomlUnset)
	parent.children[part] = child
	return child, nil
}

func (s *tomlSemantic) openHeaderTarget(node *tomlNode, part string, array bool) (*tomlNode, error) {
	if array {
		if node.kind != tomlUnset && node.kind != tomlArrayTable {
			return nil, fmt.Errorf("array table conflicts at %q", part)
		}
		if err := s.budget.addNodes(1); err != nil {
			return nil, err
		}
		node.kind = tomlArrayTable
		entry := newTOMLNode(tomlExplicitTable)
		node.entries = append(node.entries, entry)
		return entry, nil
	}
	if node.kind != tomlUnset && node.kind != tomlImplicitTable {
		return nil, fmt.Errorf("duplicate or conflicting table %q", part)
	}
	node.kind = tomlExplicitTable
	return node, nil
}

func latestTOMLArrayEntry(node *tomlNode) *tomlNode {
	if node.kind != tomlArrayTable || len(node.entries) == 0 {
		return node
	}
	return node.entries[len(node.entries)-1]
}

// makeTOMLHeaderPrefix 校验表头路径上的中间段。TOML 1.0:点号键所建的表可以用 [table] 定义子表
// (`a.b = 1` 之后的 `[a.c]` 合法,真机 codex 也接受),但不能被表头重新定义——那由 openHeaderTarget 拒绝。
func makeTOMLHeaderPrefix(node *tomlNode, part string) error {
	switch node.kind {
	case tomlUnset:
		node.kind = tomlImplicitTable
	case tomlImplicitTable, tomlExplicitTable, tomlArrayTable, tomlDottedTable:
	default:
		return fmt.Errorf("table prefix conflicts at %q", part)
	}
	return nil
}
