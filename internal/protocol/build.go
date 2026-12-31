// What the host and the builder VM's caspian-init say about a build, on PortBuild.
//
// Key responsibilities:
//
//   - Header: the line that starts a build ([BuildHeader]): the Containerfile, the org's base, the
//     configured tools for the build argument [ToolsArg], and whether to use the cache.
//   - Base: the builder's answers about the org's base image.
//   - Log: the lines of a build log that give its result, the dev user's IDs and the image's ID.

package protocol

import (
	"bufio"
	"encoding/base64"
	"fmt"
	"io"
	"slices"
	"strings"
)

// BuildResultPrefix starts the last line of a build log: "<prefix> ok" or
// "<prefix> failed: <reason>".
const BuildResultPrefix = "CASPIAN-BUILD-RESULT"

// BuildDevPrefix starts the line of a build log that gives the dev user's
// uid and gid in the built image: "<prefix> <uid> <gid>". Shared folders
// show the host user's files as owned by them.
const BuildDevPrefix = "CASPIAN-BUILD-DEV"

// BuildImagePrefix starts the line of a build log that gives the built
// image's ID, which tells two builds of the same Containerfile apart.
const BuildImagePrefix = "CASPIAN-BUILD-IMAGE"

// BuildHeaderPrefix starts the line the host sends before a build's context:
// "<prefix> <Containerfile>", the Containerfile's path inside the context,
// followed by " <base image> <base version>" when the Containerfile starts from
// the org's base image, and " no-cache" for a build without the cache. A
// field "tools=<base64>" right after the prefix gives the tools (see
// [BuildHeader]).
const BuildHeaderPrefix = "CASPIAN-BUILD"

// Answers of the builder about the org's base image: when it needs to build
// it, the host sends a line with a size, then the base's folder as a tar
// stream of that size, before the context.
const (
	BaseNeeded  = "BASE NEEDED"
	BasePresent = "BASE PRESENT"
)

// ToolsArg is the build argument that gives a build the configured tools,
// for the Containerfiles that declare it (ARG CASPIAN_TOOLS), so that
// `RUN caspian-guest tools install` installs them.
const ToolsArg = "CASPIAN_TOOLS"

// BuildHeader is what the host says before a build's context.
type BuildHeader struct {
	// Containerfile is the Containerfile's path inside the context.
	Containerfile string
	// BaseImage and BaseVersion name the org's base image and its version (a
	// hash of its folder), when the Containerfile starts from it; empty
	// otherwise.
	BaseImage   string
	BaseVersion string
	// NoCache builds every layer again instead of reusing the build cache.
	NoCache bool
	// Tools is the value of the ToolsArg build argument: the project's
	// tools with their options, as YAML, such as
	//
	//	claude-code: {version: "2.1.332"}
	//	developer-basic: true
	//
	// It is empty when the Containerfile does not declare the argument, which
	// the builder then does not pass: buildah warns about an argument that a
	// Containerfile does not declare.
	Tools string
}

// noCacheField ends a build header that asks for a build without the cache.
const noCacheField = "no-cache"

// toolsField starts the build header's field with the tools, in base64, since
// their YAML has spaces and line ends; it comes first after the prefix.
const toolsField = "tools="

// WriteBuildHeader writes the line that starts a build.
func WriteBuildHeader(w io.Writer, h BuildHeader) error {
	line := BuildHeaderPrefix
	if h.Tools != "" {
		line += " " + toolsField + base64.StdEncoding.EncodeToString([]byte(h.Tools))
	}
	line += " " + h.Containerfile
	if h.BaseImage != "" {
		line += " " + h.BaseImage + " " + h.BaseVersion
	}
	if h.NoCache {
		line += " " + noCacheField
	}
	_, err := fmt.Fprintln(w, line)
	return err
}

// ReadBuildHeader reads the line that starts a build. The Containerfile's path
// must stay inside the context.
func ReadBuildHeader(r *bufio.Reader) (BuildHeader, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return BuildHeader{}, fmt.Errorf("build header: %w", err)
	}
	fields := strings.Fields(strings.TrimSuffix(line, "\n"))
	var tools string
	if len(fields) > 1 && strings.HasPrefix(fields[1], toolsField) {
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(fields[1], toolsField))
		if err != nil {
			return BuildHeader{}, fmt.Errorf("the build header's tools: %w", err)
		}
		tools = string(decoded)
		fields = slices.Delete(fields, 1, 2)
	}
	noCache := (len(fields) == 3 || len(fields) == 5) && fields[len(fields)-1] == noCacheField
	if noCache {
		fields = fields[:len(fields)-1]
	}
	if (len(fields) != 2 && len(fields) != 4) || fields[0] != BuildHeaderPrefix {
		return BuildHeader{}, fmt.Errorf("unexpected build header %q", line)
	}
	h := BuildHeader{Containerfile: fields[1], NoCache: noCache, Tools: tools}
	if strings.HasPrefix(h.Containerfile, "/") || strings.Contains("/"+h.Containerfile+"/", "/../") {
		return BuildHeader{}, fmt.Errorf("unexpected build header %q", line)
	}
	if len(fields) == 4 {
		h.BaseImage, h.BaseVersion = fields[2], fields[3]
	}
	return h, nil
}
