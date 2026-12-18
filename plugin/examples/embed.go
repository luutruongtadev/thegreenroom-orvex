// Package examples contains the session workflows installed by orvex_init.
package examples

import "embed"

//go:embed *.bpmn *.yaml
var Files embed.FS
