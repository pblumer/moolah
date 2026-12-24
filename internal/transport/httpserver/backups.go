package httpserver

import (
	"net/http"
	"time"

	"github.com/pblumer/moolah/internal/backup"
)

type backupPlan struct {
	Folder string `json:"folder"`
	Days   int    `json:"days"`
	Keep   int    `json:"keep"`
}

type backupFile struct {
	Name string    `json:"name"`
	Made time.Time `json:"made"`
	Size int64     `json:"size"`
}

type backupView struct {
	Plan *backupPlan `json:"plan,omitempty"`
	// Changeable is false at the door for other devices, which does not learn
	// where the backups are either.
	Changeable bool       `json:"changeable"`
	Running    bool       `json:"running"`
	Overdue    bool       `json:"overdue"`
	SameDisk   bool       `json:"same_disk"`
	Last       *time.Time `json:"last,omitempty"`
	Next       *time.Time `json:"next,omitempty"`
	Failed     *time.Time `json:"failed,omitempty"`
	// Failure is a code like those of errors.
	Failure string       `json:"failure,omitempty"`
	Files   []backupFile `json:"files"`
}

// some leaves out a time that never was.
func some(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func (a *api) getBackups(w http.ResponseWriter, r *http.Request, c caller) {
	s, err := c.backups.Status(r.Context(), c.person.ID)
	if err != nil {
		a.fail(w, err)
		return
	}
	out := backupView{Changeable: !a.door.remote(), Files: []backupFile{}}
	if s.Record != nil {
		out.Plan = &backupPlan{"", s.Days, s.Keep}
		out.Running, out.Overdue, out.SameDisk = s.Running, s.Overdue, s.SameDisk
		out.Last, out.Next, out.Failed = some(s.Succeeded), some(s.Next), some(s.Failed)
		if s.Failure != "" {
			out.Failure = "backup_" + string(s.Failure)
		}
		if out.Changeable {
			out.Plan.Folder = s.Folder
			for _, f := range s.Files {
				out.Files = append(out.Files, backupFile{f.Name, f.Made, f.Size})
			}
		}
	}
	reply(w, http.StatusOK, out)
}

func (a *api) saveBackups(w http.ResponseWriter, r *http.Request, c caller) {
	var in backupPlan
	if !a.read(w, r, &in) {
		return
	}
	a.noContent(w, c.backups.Save(r.Context(), c.person.ID, backup.Plan{Folder: in.Folder, Days: in.Days, Keep: in.Keep}))
}

// startBackup answers before the backup is finished; getBackups tells how it goes.
func (a *api) startBackup(w http.ResponseWriter, r *http.Request, c caller) {
	if err := c.backups.Start(r.Context(), c.person.ID); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
