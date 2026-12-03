// SPDX-License-Identifier: AGPL-3.0-or-later

// Package version is the app's version, which the program reports to mail servers, kits and
// MCP clients. Its one source is build/darwin/Info.plist: the main package embeds that file and
// sets App from it, so the version a release shows is the one it reports.
package version

// App is the app's version; "dev" until the main package sets it.
var App = "dev"
