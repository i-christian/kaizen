package tutor

import "qlikrasen/frontend/pkg/hubshell"

func TutorHubTabs() []hubshell.HubTab {
	return []hubshell.HubTab{
		{Label: "Booking Slots", Key: "availability", Icon: "fas fa-clock"},
		{Label: "My Subjects", Key: "my-subjects", Icon: "fas fa-book"},
		{Label: "Live Sessions", Key: "sessions", Icon: "fas fa-video"},
		{Label: "Classes", Key: "classes", Icon: "fas fa-users"},
		{Label: "Assignment Gigs", Key: "gigs", Icon: "fas fa-tasks"},
		{Label: "My Catalog", Key: "catalog", Icon: "fas fa-store-alt"},
		{Label: "Library", Key: "library", Icon: "fas fa-graduation-cap"},
	}
}
