// `caspian net log`: an instance's connection log.
//
// It shows every decision with its name, port and deciding rule, or the allow rules that would
// allow what was blocked, and can follow new decisions.
//
// Key responsibilities:
//
//   - Lines: [Manager.NetLog] writes the log one line per decision, skips the lines it cannot
//     parse, and says when the instance does not exist or has no connections yet.
//   - Suggestions: with --suggest, it writes the allow rules for what the whole log shows as
//     blocked, in an entry named after the project.
//   - Follow: with --follow, it checks for new lines every half second until the command ends,
//     and reads a partial last line again once it is complete.

package instance

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"caspian/internal/network"
)

// NetLog writes an instance's connection log to w. With suggest it writes
// the allow rules for what was blocked instead; with follow it keeps writing
// new decisions until ctx ends.
func (m Manager) NetLog(ctx context.Context, id ID, w io.Writer, follow, suggest bool) error {
	f, err := os.Open(filepath.Join(m.dirs(id).State, netLogFile))
	if errors.Is(err, fs.ErrNotExist) {
		if found, _ := exists(m.dirs(id)); !found {
			return fmt.Errorf("there is no instance %s", id)
		}
		return fmt.Errorf("instance %s has no connections yet", id)
	}
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	reader := bufio.NewReader(f)
	var events []network.Event
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 && line[len(line)-1] == '\n' {
			if e, parseErr := network.ParseEvent(line); parseErr == nil {
				if suggest {
					events = append(events, e)
				} else {
					_, _ = fmt.Fprintln(w, network.FormatEvent(e))
				}
			}
			continue
		}
		if !errors.Is(err, io.EOF) {
			return err
		}
		// A partial last line is read again once it is complete.
		if _, err := f.Seek(-int64(len(line)), io.SeekCurrent); err != nil {
			return err
		}
		reader.Reset(f)
		if suggest {
			return network.WriteSuggestion(w, m.Config.Project.Name, network.Suggest(events, m.Config.HostAddrs()))
		}
		if !follow {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(500 * time.Millisecond):
		}
	}
}
