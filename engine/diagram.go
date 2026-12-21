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
	// AttachedTo is the task a boundary event sits on, empty when it
	// belongs to a subprocess or the process.
	AttachedTo string `json:",omitempty"`
}

func (e *Engine) Diagram(ctx context.Context, t, id string, humanOnly bool, step ...string) (Diagram, error) {
	i, err := e.Get(ctx, t, id)
	if err != nil {
		return Diagram{}, err
	}
	tokens := i.Tokens()
	if humanOnly || len(step) > 0 && step[0] != "" {
		found := false
		for _, w := range i.Waits {
			if w.Status == "human" && eligible(ctx, w) && (len(step) == 0 || step[0] == "" || step[0] == w.Step) {
				i, err = i.taskView(w.Step)
				found = true
				break
			}
		}
		if !found {
			return Diagram{}, ErrConflict
		}
	}
	d, err := e.Definition(ctx, t, i.Version)
	if err != nil {
		return Diagram{}, err
	}
	graph, err := d.graph()
	return Diagram{Instance: i, Graph: graph, Tokens: tokens}, err
}
