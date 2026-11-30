package student

import "qlikrasen/frontend/pkg/hubshell"

func StudentHubTabs() []hubshell.HubTab {
	return []hubshell.HubTab{
		{Label: "My Schedule", Key: "schedule", Icon: "fas fa-calendar-alt"},
		{Label: "My Classes", Key: "classes", Icon: "fas fa-users"},
		{Label: "Assignments", Key: "requests", Icon: "fas fa-pencil-ruler"},
		{Label: "Library", Key: "library", Icon: "fas fa-graduation-cap"},
	}
}
