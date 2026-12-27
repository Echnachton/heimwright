package playbook

// Starter returns the example content that a new workspace begins with.
func Starter() ([]Block, []Playbook, map[string]string) {
	action := func(id, title string, params map[string]Param) []ActionStep {
		return []ActionStep{{Action: id, Title: title, Params: params}}
	}
	v := func(s string) Param { return Param{Value: s} }
	blocks := []Block{
		{ID: "update", Name: "Update package list", Description: "Refreshes what can be installed",
			Actions: action("cache", "Update package list", nil)},
		{ID: "nginx", Name: "Install Nginx", Description: "Adds the web server",
			Actions: action("package", "Install Nginx", map[string]Param{"name": v("nginx"), "state": v("present")})},
		{ID: "site", Name: "Apply site settings", Description: "Writes the config from a template",
			Actions: action("template", "Apply site settings", map[string]Param{"src": v("site.conf.j2"), "dest": v("/etc/nginx/conf.d/site.conf")}),
			Inputs: map[string]Input{
				"domain":    {Label: "Website address", Type: Text, Default: "example.com"},
				"http_port": {Label: "Web port", Type: Port, Default: "80"},
			}},
		{ID: "service", Name: "Start web server", Description: "Runs now and after reboot",
			// Restarted, not started, so a changed site config takes effect.
			Actions: action("service", "Start web server", map[string]Param{"name": v("nginx"), "state": v("restarted"), "enabled": v("true")})},
	}
	playbooks := []Playbook{
		{ID: "web-server", Name: "Set up a web server", Description: "Install Nginx, apply settings and start it.",
			Steps: []Step{{ID: "s1", Block: "update"}, {ID: "s2", Block: "nginx"}, {ID: "s3", Block: "site"}, {ID: "s4", Block: "service"}}},
		{ID: "refresh", Name: "Refresh packages", Description: "Update the list of available packages.",
			Steps: []Step{{ID: "s1", Block: "update"}}},
	}
	files := map[string]string{"site.conf.j2": `server {
    listen {{ http_port }};
    server_name {{ domain }};
    root /var/www/html;
}
`}
	return blocks, playbooks, files
}
