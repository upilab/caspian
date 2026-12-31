// Tables whose cells have styles.
//
// text/tabwriter would count the color codes as width, so [Printer.Write] pads the columns by
// visible width, with two spaces between them and a dimmed header, and cleans each cell's text,
// which may come from a VM.
//
// Key responsibilities:
//
//   - Tables: [Table] holds a header and rows of [Cell], each cell with its text and style, with
//     the columns to align to the right and an indent for every line.
//   - Writing: [Printer.Write] cleans each cell's text, pads each column to its widest visible
//     text, and dims the header.

package ui

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Cell is a table cell: its text and its style.
type Cell struct {
	Text  string
	Style Style
}

// Table is rows of cells under a header, written with two spaces between
// columns; the header is dimmed.
type Table struct {
	Header []string
	Rows   [][]Cell
	// Right lists the columns aligned to the right, such as numbers.
	Right map[int]bool
	// Indent starts every line, inside a card for example.
	Indent string
}

// Add appends a row.
func (t *Table) Add(cells ...Cell) { t.Rows = append(t.Rows, cells) }

// Write writes the table. The cells' text is cleaned (see Clean): a cell
// may come from a VM, such as a process's command line.
func (p *Printer) Write(t Table) {
	for _, row := range t.Rows {
		for i := range row {
			row[i].Text = Clean(row[i].Text)
		}
	}
	widths := make([]int, len(t.Header))
	for i, h := range t.Header {
		widths[i] = utf8.RuneCountInString(h)
	}
	for _, row := range t.Rows {
		for i, c := range row {
			if i < len(widths) {
				widths[i] = max(widths[i], utf8.RuneCountInString(c.Text))
			}
		}
	}
	header := make([]Cell, len(t.Header))
	for i, h := range t.Header {
		header[i] = Cell{Text: h, Style: Dim}
	}
	for _, row := range append([][]Cell{header}, t.Rows...) {
		var parts []string
		for i, c := range row {
			if i >= len(widths) {
				break
			}
			pad := strings.Repeat(" ", widths[i]-utf8.RuneCountInString(c.Text))
			text := p.Paint(c.Style, c.Text)
			if t.Right[i] {
				text = pad + text
			} else if i < len(row)-1 {
				text += pad
			}
			parts = append(parts, text)
		}
		_, _ = fmt.Fprintln(p.w, t.Indent+strings.TrimRight(strings.Join(parts, "  "), " "))
	}
}
