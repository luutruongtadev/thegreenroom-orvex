package engine

import (
	"fmt"
	"slices"
	"time"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

// Undoing is compensation under way: the steps that undo completed
// activities run one after the other, the last activity first.
type Undoing struct {
	// Throw is the token that asked for it and goes on once it is done.
	Throw string
	// Handler is the token of the step running now, Left the activities
	// still to undo.
	Handler string
	Left    []string `json:",omitempty"`
}

// origin is where a token counts for scopes and joins: a step that undoes
// something belongs to the step that asked for it, not to where it is
// drawn.
func (i *Instance) origin(token string) string {
	for _, u := range i.Undoing {
		if u.Handler == token {
			return u.Throw
		}
	}
	return token
}

// undo starts compensation at a throw. It reports true when there is
// nothing to undo.
func (i *Instance) undo(p verify.Program, s *ir.Step, token string, now time.Time) (bool, error) {
	u := &Undoing{Throw: token}
	i.Completed = slices.DeleteFunc(i.Completed, func(done string) bool {
		if !p.Undoes(s, base(done)) || !under(done, suffix(token)) && !under(token, suffix(done)) {
			return false
		}
		u.Left = append(u.Left, done)
		return true
	})
	if len(u.Left) == 0 {
		return true, nil
	}
	i.Undoing = append(i.Undoing, u)
	return false, i.undoNext(p, u, now)
}

func (i *Instance) undoNext(p verify.Program, u *Undoing, now time.Time) error {
	last := len(u.Left) - 1
	h := p.Step(p.Step(base(u.Left[last])).Compensate)
	u.Handler, u.Left = h.ID+suffix(u.Throw), u.Left[:last]
	i.Path = append(i.Path, h.ID)
	w, err := newWait(p, h, i.Variables, now, i.Revision+1)
	if err != nil {
		return err
	}
	w.Step = u.Handler
	i.call(&w)
	if slices.ContainsFunc(i.Waits, func(o Wait) bool { return o.Step == w.Step }) {
		return fmt.Errorf("%s: it is already undoing another run of the same step", h.ID)
	}
	i.Waits = append(i.Waits, w)
	return nil
}

// undone goes on after one step that undoes has completed. It returns the
// throw to continue from once nothing is left.
func (i *Instance) undone(p verify.Program, handler string, now time.Time) (string, error) {
	for k, u := range i.Undoing {
		if u.Handler != handler {
			continue
		}
		if len(u.Left) > 0 {
			return "", i.undoNext(p, u, now)
		}
		i.Undoing = slices.Delete(i.Undoing, k, k+1)
		return u.Throw, nil
	}
	return "", ErrConflict
}
