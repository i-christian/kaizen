package support

import (
	"qlikrasen/internal/database"
)

func getClassStatusStyle(status database.TutoringClassStatus) string {
	switch status {
	case database.TutoringClassStatusDraft:
		return "bg-slate-100 text-slate-700 dark:bg-slate-800 dark:text-slate-300"
	case database.TutoringClassStatusCompleted:
		return "bg-amber-100 text-amber-700 dark:bg-amber-900/30 dark:text-amber-400"
	default:
		return "bg-rose-100 text-rose-700 dark:bg-rose-900/30 dark:text-rose-400"
	}
}

type ClassesFilter struct {
	Search string
	Status string
}
