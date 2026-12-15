// Package packs carries the packs yardr ships inside the binary, so one can
// be named where a directory would be given: `yardr pack check starter`
// works with no checkout beside the binary. A pack here is data, read as
// any other (internal/pack) and installed under the yard's home by an
// import; the installed copies are what a yard reads.
package packs

import (
	"embed"
	"io/fs"
)

// FS holds each embedded pack as a directory of its name: starter/pack.yaml
// and the files it names. starter is written for a depot that is a git
// repository, dir for one that is a plain directory. contributors is for a
// git depot too, beside the flow the depot follows: what comes to its
// repository from outside, an issue or a pull request, as a bead. design is
// beside the depot's flow too: the lane a bead of type design takes, from a
// drafted document to a decision. ci-red is beside the depot's flow too:
// a failed CI run on the base branch, as a bead. website is for a git depot
// too, instead of the starter: its line with a deploy stage after landing,
// for a website on the user's own Void platform. Of kind
// source, for the yard itself: linear, github, PostHog, Google and
// Cloudflare, each service's declaration (linear's and github's with the
// commands they name; PostHog's with its hook's normalize; Google's as
// six packs, google-mail, google-drive, google-drive-shared, google-docs,
// google-calendar and google-sheets, one per thing a person turns on, and
// google-chat, which hears a Chat app apart from them; Cloudflare's as one
// declaration whose every call the yard makes itself, with no command
// beside it), one pack per service that tells a user
// outside the yard, a declaration with the notify key that sends and no
// commands, webhook, one declaration for every service that POSTs to
// a URL or takes one (Zapier, Make, n8n), whose credential is that URL,
// and routine, the giving half of the routine told beside a phone: a
// declaration of its URL credential alone, whose telling is the adapter
// yardr has in Go.
// pageframe is of no kind, for no depot's flow and no integration: the page
// frame yardr brings, one HTML file and nothing beside it.
//
//go:embed starter dir contributors design ci-red linear github google-mail google-drive google-drive-shared google-docs google-calendar google-sheets google-chat cloudflare pushover telegram slack posthog webhook routine website pageframe
var FS embed.FS

// Starter and Dir are the embedded packs by the kind of depot each is
// written for: a git depot's beads are built on branches and landed on a
// base, a dir depot's are worked in the directory itself and land nowhere,
// so neither pack's roles and flows fit the other kind.
const (
	Starter = "starter"
	Dir     = "dir"
)

// Contributors is the embedded pack for what comes to a git depot's
// repository from outside. It is no depot's default: it has flows for the
// types issue and pr alone, and is imported beside the pack the depot
// follows for its own work.
const Contributors = "contributors"

// Design is the embedded pack for a git depot's designs. It is no depot's
// default either: it has one flow, for the type design, and is imported
// beside the pack the depot follows for its own work.
const Design = "design"

// CiRed is the embedded pack for a git depot's failed CI runs. It is no
// depot's default either: it has no flow, only the line that makes a bead
// of a failed run on the base branch, and is imported beside the pack the
// depot follows for its own work.
const CiRed = "ci-red"

// Website is the embedded pack for a git depot's website. It is no depot's
// default either: it is imported instead of the starter, whose line it
// carries with a deploy stage after landing.
const Website = "website"

// PageFrame is the embedded pack that carries the default page frame: the
// frame a page is made in where no depot's or yard's pack names another. It
// is a frame alone, with no flow, group or source, and its frame is read from
// the binary as it stands, so a yard that imported nothing has one.
const PageFrame = "pageframe"

// Linear is the embedded pack for Linear itself, of kind source: it is
// imported into the yard, and into no depot.
const Linear = "linear"

// GitHub is the embedded pack for GitHub itself, of kind source: it is
// imported into the yard, and into no depot.
const GitHub = "github"

// Cloudflare is the embedded pack for Cloudflare itself, of kind
// source: it is imported into the yard, and into no depot.
const Cloudflare = "cloudflare"

// Embedded is how the record of an import begins when the pack came from
// here and not from a directory; the yardr build follows it.
const Embedded = "embedded"

// Carries reports whether the binary carries a pack of that name: a
// yard without its source is told `yardr pack apply <name>` brings it.
func Carries(name string) bool {
	_, err := fs.Stat(FS, name+"/pack.yaml")
	return err == nil
}
