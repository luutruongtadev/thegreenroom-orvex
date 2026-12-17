package engine

import "context"

// Diagram exposes the pinned graph without the definition source or expressions.
type Diagram struct {
	Instance Instance
	Nodes    []Node
}
type Node struct {
	ID, Name, Kind string
	Next           []string
}

func (e *Engine) Diagram(ctx context.Context, t, id string, humanOnly bool) (Diagram, error) {
	i, err := e.Get(ctx, t, id)
	if err != nil {
		return Diagram{}, err
	}
	if humanOnly && i.Status != "human" {
		return Diagram{}, ErrConflict
	}
	d, err := e.Definition(ctx, t, i.Version)
	if err != nil {
		return Diagram{}, err
	}
	p, err := d.program()
	if err != nil {
		return Diagram{}, err
	}
	graph := Diagram{Instance: i}
	for _, s := range p.Plan().Steps {
		graph.Nodes = append(graph.Nodes, Node{s.ID, s.Name, s.Kind, s.Next})
	}
	return graph, nil
}
