package tutor

import (
	"qlikrasen/internal/database"
)

type SubjectOption struct {
	VariantID   string
	DisplayName string
}

type ClassRosterResult struct {
	Students   []database.GetClassRosterPaginatedRow
	NextCursor string
	TotalCount int64
}
