// Package wabby holds the texts the console shows on its About pages: the license, the notices
// of the bundled software and the changelog. They are built into the program, so they can be
// read without a connection.
package wabby

import _ "embed"

//go:embed LICENSE
var License string

//go:embed NOTICE
var Notice string

//go:embed CHANGELOG.md
var Changelog string
