package engine

import "context"

// Diagram exposes the pinned graph without the definition source or expressions.
type Diagram struct {
	Instance Instance
	Graph
	Tokens []Token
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
	graph, err := d.graph()
	return Diagram{Instance: i, Graph: graph, Tokens: i.Tokens()}, err
}
