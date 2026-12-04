package documents

import fastdb "github.com/Sanu-2004/fastdb/bindings/go"

const maxProjectionPaths = 32

type projectionNode struct {
	children map[string]*projectionNode
	selected bool
}

func parseProjection(input any) (*projectionNode, error) {
	fields, ok := input.([]any)
	if !ok {
		return nil, fastdb.InvalidArgument
	}
	if len(fields) > maxProjectionPaths {
		return nil, fastdb.LimitExceeded
	}
	root := &projectionNode{}
	for _, field := range fields {
		path, err := patchPointer(field)
		if err != nil {
			return nil, err
		}
		if len(path) == 0 || path[0] == "_rev" || (path[0] == "_id" && len(path) != 1) {
			return nil, fastdb.InvalidArgument
		}
		node := root
		for _, token := range path {
			if node.selected {
				return nil, fastdb.InvalidArgument
			}
			if node.children == nil {
				node.children = make(map[string]*projectionNode)
			}
			if node.children[token] == nil {
				node.children[token] = &projectionNode{}
			}
			node = node.children[token]
		}
		if node.selected || len(node.children) != 0 {
			return nil, fastdb.InvalidArgument
		}
		node.selected = true
	}
	return root, nil
}

func (node *projectionNode) project(value any) (any, bool) {
	if node.selected {
		return value, true
	}
	switch value := value.(type) {
	case map[string]any:
		projected := make(map[string]any)
		for token, child := range node.children {
			member, exists := value[token]
			if !exists {
				continue
			}
			if projectedMember, found := child.project(member); found {
				projected[token] = projectedMember
			}
		}
		return projected, len(projected) != 0
	case []any:
		var projected []any
		for token, child := range node.children {
			index, ok := patchIndex(token, len(value), false)
			if !ok {
				continue
			}
			if projectedMember, found := child.project(value[index]); found {
				if projected == nil {
					projected = make([]any, len(value))
				}
				projected[index] = projectedMember
			}
		}
		return projected, projected != nil
	default:
		return nil, false
	}
}
