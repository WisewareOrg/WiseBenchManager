// Package records puts together what a build did: from what BitBake printed, and from the buildstats files that a run can
// keep. All of it is text.
package records

import (
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/bitbake"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
)

// Detail is what a build did, from its BitBake calls and the files its run kept of it, which may be none.
func Detail([]*bitbake.Call, Files, console.Time, console.Time) boundary.BuildDetail {
	return boundary.BuildDetail{}
}
