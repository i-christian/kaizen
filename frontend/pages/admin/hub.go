package admin

import "qlikrasen/frontend/pkg/hubshell"

func SystemHubTabs() []hubshell.HubTab {
	return []hubshell.HubTab{
		{Label: "Platform Settings", Key: "settings", Icon: "fas fa-sliders-h"},
		{Label: "Subjects Taxonomy", Key: "subjects", Icon: "fas fa-book"},
		{Label: "Staff Permissions", Key: "permissions", Icon: "fas fa-user-shield"},
	}
}
