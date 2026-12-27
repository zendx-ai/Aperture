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

// If an edit can run at the review boundary, schedule it first. Otherwise
// let it queue behind the reviewed snapshot without racing a timeout.
func SetReviewedRunScheduleForTest(w *Workspace, edit func(), done <-chan struct{}) {
	w.authorityScheduling = &authorityScheduling{runReviewed: func() {
		canEdit := w.lifecycleMu.TryLock()
		if canEdit {
			w.lifecycleMu.Unlock()
		}
		started := make(chan struct{})
		go func() { close(started); edit() }()
		<-started
		if canEdit {
			<-done
		}
	}}
}
