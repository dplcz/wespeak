package service

// BuildVersion and BuildCommit are injected at build time via -ldflags.
var (
	BuildVersion = "dev"
	BuildCommit  = "none"
)
