package api

import (
	"heimwright/internal/catalog"
	"heimwright/internal/store"
)

// Session is what the apps need to know after signing in.
type Session struct {
	User       store.User        `json:"user"`
	Workspaces []store.Workspace `json:"workspaces"`
	Actions    []catalog.Action  `json:"actions"`
}

// Saved is returned after a successful write.
type Saved struct {
	ETag string `json:"etag"`
}

// Error is the body of every failed API call.
type Error struct {
	Error string `json:"error"`
}
