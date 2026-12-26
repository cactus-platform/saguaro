module github.com/cactus-platform/saguaro/cli

go 1.26.0

require (
	github.com/cactus-platform/saguaro/sdk/go v0.0.0
	github.com/spf13/cobra v1.10.2
	golang.org/x/term v0.49.0
)

require (
	github.com/cactus-platform/graft v1.0.0
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/spf13/pflag v1.0.9 // indirect
	golang.org/x/sys v0.51.0 // indirect
)

replace github.com/cactus-platform/saguaro/sdk/go => ../sdk/go
