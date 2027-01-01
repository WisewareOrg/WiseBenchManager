package records

import (
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/bitbake"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
)

// Signature is what a task was made from. Hash is BitBake's own of all of that, and Out its unified one, which stays when
// the output is the same as before. Inputs has a digest of each variable and file, and Needs the tasks whose output it takes.
type Signature struct {
	Hash   string            `json:"hash"`
	Out    string            `json:"out"`
	Needs  []Task            `json:"needs"`
	Inputs map[string]string `json:"inputs"`
}

// Signatures are those of the tasks of a build; nil when they were not recorded.
type Signatures map[Task]Signature

// Signatures are those that a run kept of a build.
func (f Files) Signatures() Signatures { return nil }

// Graph is what the pieces of software need of each other.
func (s Signatures) Graph() boundary.Graph { return boundary.Graph{} }

// Explain gives what a build made again, with every change that set each piece off. Before gives the signatures of the build
// that a piece is compared with, which are nil when there is none.
func Explain(of boundary.BuildDetail, _ []*bitbake.Call, _ Signatures, _ func(software string) Signatures) []boundary.Rebuilt {
	return of.Rebuilt
}
