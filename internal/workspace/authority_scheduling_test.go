package workspace

import "aperture/internal/domain"

// SetAuthoritySchedulingForTest installs barriers before commands are issued.
// It exposes scheduling only; assertions still use Workspace commands/HTTP.
func SetAuthoritySchedulingForTest(w *Workspace, admission func(domain.Command), commit, validated func(), control func(domain.Command)) {
	w.authorityScheduling = &authorityScheduling{admission: admission, commit: commit, validated: validated, control: control}
}

func SetExportSchedulingForTest(w *Workspace, stage func()) {
	w.authorityScheduling = &authorityScheduling{exportStage: stage}
}
