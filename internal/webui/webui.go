// Package webui holds the parts of the browser pages that the file server's
// pages and the admin interface share: the menu in the corner of the header,
// with the icons it draws, and the Credentials overlay, which changes the
// signed in account's password. The admin interface cannot read the file
// server's assets, since the file server imports it, so what both show lives
// here, once: a page added to the menu is added for every page that has it.
//
// The menu is a template that defines "icons", the symbols every page draws
// with, and "session", the menu itself. A page parses it beside its own,
// puts {{template "icons"}} at the top of its body and executes
// {{template "session" .}} with a Menu in its header.
//
// The overlay is a template, a style sheet and a script. A page parses the
// template beside its own, puts the style after its own and the script after
// its own, and executes {{template "credentials" .}} with a value that has the
// fields Credentials, where the form posts to, and User, whose password it
// changes. A button with the attribute data-credentials opens it; a page whose
// body has the class profile opens it at once and goes to / once it closes.
package webui

import (
	_ "embed"
	"html/template"
)

var (
	//go:embed menu.html
	menuHTML string
	//go:embed credentials.html
	credentialsHTML string
	//go:embed credentials.css
	credentialsCSS string
	//go:embed credentials.js
	credentialsJS string
)

// Menu is what the menu in the corner of the header offers. Each link is
// empty where the page it leads to is not offered to whoever is looking.
type Menu struct {
	// User is the signed in account, empty when nobody is. It is filled only
	// for a request that came in with a session token: someone who
	// authenticated with a header has no session to log out of, and offering
	// the button would be a lie.
	User string
	// CanLogin says an account that may use the form exists and nobody is
	// signed in, which is what puts the Log in button on the page.
	CanLogin bool
	Login    string
	Logout   string
	// Credentials is where the Credentials overlay posts a password change,
	// empty where nobody is signed in with a session or passwords cannot be
	// changed here.
	Credentials string
	// Admin is the link to the admin interface, empty for everyone but an
	// admin account signed in with a session while the interface is on, and
	// on the admin interface itself.
	Admin string
	// Registry is the link to the registry page, empty while the registry is
	// off or for an account that is signed in and may not use it.
	Registry string
	// Trash is the link to the Trash page, empty while there is no trash and
	// for everyone but an admin account signed in with a session.
	Trash string
	// Disks is the link to the Disks page, empty while there is no disks
	// folder and for everyone but an admin account signed in with a session.
	Disks string
	// Radio is the link to the Radio page, empty for everyone but an
	// account signed in with a session that may read a radio repository.
	Radio string
	// Page is the name of the page the header is on, which is what the menu
	// is labelled with, and Files the link back to the listing from a page
	// that is not it.
	Page  string
	Files string
	// Servers are the stored servers the menu opens, between the registry and
	// the admin interface, for a session that may browse them. Remote says
	// the page is one of them.
	Servers []MenuLink
	Remote  bool
}

// MenuLink is a stored server in the menu.
type MenuLink struct {
	Name string
	Link string
}

// MenuTemplate is the template that defines "icons" and "session".
func MenuTemplate() string { return menuHTML }

// CredentialsTemplate is the template that defines "credentials".
func CredentialsTemplate() string { return credentialsHTML }

// CredentialsStyle is the overlay's style, to follow the page's own.
func CredentialsStyle() template.CSS { return template.CSS(credentialsCSS) }

// CredentialsScript is the overlay's script, to follow the page's own.
func CredentialsScript() template.JS { return template.JS(credentialsJS) }
