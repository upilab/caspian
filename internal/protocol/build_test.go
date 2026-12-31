// Tests for what the host and the builder say about a build.
//
// These tests need no VM. They check the build header both ways, with the tools' YAML, and that a
// header with a Containerfile outside the context or with broken fields is refused.
package protocol

import (
	"bufio"
	"bytes"
	"strings"
	"testing"
)

func TestBuildHeader(t *testing.T) {
	for _, h := range []BuildHeader{
		{Containerfile: "images/Containerfile"},
		{Containerfile: "Containerfile", BaseImage: "caspian/1/ubuntu:26.04", BaseVersion: "0a1b2c3d4e5f"},
		{Containerfile: "Containerfile", NoCache: true},
		{Containerfile: "Containerfile", BaseImage: "caspian/1/ubuntu:26.04", BaseVersion: "0a1b2c3d4e5f", NoCache: true},
		{Containerfile: "Containerfile", Tools: "claude-code: {version: \"2.1.300\"}\nopencode: true\n", NoCache: true},
		{Containerfile: "Containerfile", BaseImage: "caspian/1/ubuntu:26.04", BaseVersion: "0a1b2c3d4e5f", Tools: "{}\n"},
	} {
		var buf bytes.Buffer
		if err := WriteBuildHeader(&buf, h); err != nil {
			t.Fatal(err)
		}
		got, err := ReadBuildHeader(bufio.NewReader(&buf))
		if err != nil || got != h {
			t.Fatalf("got %+v, %v", got, err)
		}
	}
	for _, bad := range []string{"CASPIAN-BUILD ../Containerfile\n", "CASPIAN-BUILD /etc/passwd\n", "OTHER x\n",
		"CASPIAN-BUILD a/../../b\n", "CASPIAN-BUILD Containerfile base\n",
		"CASPIAN-BUILD tools=!!! Containerfile\n"} {
		if _, err := ReadBuildHeader(bufio.NewReader(strings.NewReader(bad))); err == nil {
			t.Errorf("%q: want an error", bad)
		}
	}
}
