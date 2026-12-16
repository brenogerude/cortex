// internal/containers/move_keep.go - what this machine remembers of moves:
// what leaves it (stopped, until it runs on the other one) and what is
// coming. No variable of a stack is in it.
package containers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"

	"cortex/api/internal/types"
)

const movesFile = "moves.json"

// moves is movesFile, by move id.
type moves struct {
	Out map[string]moveOut `json:"out,omitempty"`
	In  map[string]moveIn  `json:"in,omitempty"`
}

// moveOut is what was stopped here for a move.
type moveOut struct {
	What types.MoveWhat `json:"what"`
	To   string         `json:"to"`
	// Kept is what to put back, by container id.
	Kept map[string]keptOut `json:"kept"`
	// Clean is what to delete with it, by path.
	Clean []string `json:"clean,omitempty"`
	// Done: it runs on the other machine and this is being removed.
	Done bool `json:"done,omitempty"`
}

type keptOut struct {
	Restart string `json:"restart"`
	Tries   int    `json:"tries,omitempty"`
	Ran     bool   `json:"ran"`
}

// moveIn is a stack on its way here.
type moveIn struct {
	Name    string             `json:"name"`
	From    string             `json:"from"`
	Choices []types.MoveChoice `json:"choices"`
	Images  []types.MoveImage  `json:"images"`
	Sick    []string           `json:"sick,omitempty"`
	// Up: it was started here, so it is the user's again.
	Up bool `json:"up,omitempty"`
}

func (s *Service) moves() moves {
	s.files.Lock()
	defer s.files.Unlock()
	return s.readMoves()
}

func (s *Service) readMoves() moves {
	v := moves{Out: map[string]moveOut{}, In: map[string]moveIn{}}
	b, err := os.ReadFile(filepath.Join(s.d.Dir, movesFile))
	if err == nil {
		err = json.Unmarshal(b, &v)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("containers: %s: %v", movesFile, err)
	}
	return v
}

func (s *Service) changeMoves(f func(*moves)) error {
	s.files.Lock()
	defer s.files.Unlock()
	v := s.readMoves()
	f(&v)
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(s.d.Dir, movesFile), b)
}

// away says where each container that was stopped for a move went, by id.
func (s *Service) away() map[string]string {
	out := map[string]string{}
	for _, o := range s.moves().Out {
		for id := range o.Kept {
			out[id] = o.To
		}
	}
	return out
}

// atRest refuses a change that would run the same data on two machines, or
// start what is still being copied. id is "" for a whole stack.
func (s *Service) atRest(stack, id, verb string) error {
	if verb == "stop" || verb == "kill" {
		return nil
	}
	v := s.moves()
	for _, o := range v.Out {
		_, mine := o.Kept[id]
		if mine || stack != "" && o.What.Stack == stack && id == "" {
			return fmt.Errorf("it is moving to %s: wait for the move to end", o.To)
		}
	}
	for _, i := range v.In {
		if stack != "" && i.Name == stack && !i.Up {
			return fmt.Errorf("it is on its way from %s: wait for the move or cancel it", i.From)
		}
	}
	return nil
}
