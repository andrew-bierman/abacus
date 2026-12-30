package cli

import (
	"bufio"
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/taskview"
)

const exportFormats = "json|csv|markdown"

type taskExportRow struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	Priority int    `json:"priority"`
	Type     string `json:"type"`
	Assignee string `json:"assignee"`
	Title    string `json:"title"`
}

var taskExportColumns = []string{"id", "status", "priority", "type", "assignee", "title"}

var smallPriorityStrings = [...]string{"0", "1", "2", "3", "4"}

func priorityString(p int) string {
	if p >= 0 && p < len(smallPriorityStrings) {
		return smallPriorityStrings[p]
	}
	return strconv.Itoa(p)
}

func runTasksExport(rest []string, d Deps) int {
	fs := newFlagSet("tasks export")
	fs.SetOutput(d.Err)
	o := Options{SingleTracker: true}
	o.bind(fs, true, true)
	format := fs.String("format", "", "required output format ("+exportFormats+")")
	if fs.Parse(rest) != nil {
		return core.ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(d.Err, "tasks export: unexpected argument %q\n", fs.Arg(0))
		return core.ExitUsage
	}
	switch *format {
	case "json", "csv", "markdown":
	default:
		fmt.Fprintf(d.Err, "tasks export: --format must be %s\n", exportFormats)
		return core.ExitUsage
	}
	if code, ok := o.resolve(d); !ok {
		return code
	}

	ctx, cancel := d.withTimeout(cliTimeout)
	defer cancel()
	src := core.ResolveProviders(d.detectRegistry(ctx, d.Build(o).For(core.DomainTasks))).Source
	if src == nil {
		return failf(d, core.CodeNotConnected, "tasks: not connected. %s\n", core.HowToConnectFor(core.DomainTasks))
	}
	snap, err := src.Snapshot(ctx)
	if err != nil {
		return failf(d, core.CodeFor(err), "tasks export: %s\n", describeReadError(err))
	}
	for _, warning := range snap.Warnings {
		fmt.Fprintf(d.Err, "tasks export: warning: %s\n", core.Sanitize(warning))
	}

	list := taskview.Build(snap, d.now()).List(taskview.ListOptions{Preset: taskview.PresetAll, Sort: taskview.DefaultSort()})
	rows := make([]taskExportRow, len(list.Rows))
	for i, row := range list.Rows {
		rows[i] = taskExportRow{
			ID: row.ID, Status: row.Status, Priority: row.Priority,
			Type: row.Type, Assignee: row.Assignee, Title: row.Title,
		}
	}

	switch *format {
	case "json":
		err = writeTaskExportJSON(d.Out, rows, o.Demo)
	case "csv":
		err = writeTaskExportCSV(d.Out, rows)
	case "markdown":
		err = writeTaskExportMarkdown(d.Out, rows)
	}
	if err != nil {
		return failf(d, core.CodeFailed, "tasks export: could not write %s: %s\n", *format, core.Sanitize(err.Error()))
	}
	return core.ExitOK
}

func writeTaskExportJSON(w io.Writer, rows []taskExportRow, demo bool) error {
	report := struct {
		Rows []taskExportRow `json:"rows"`
	}{Rows: rows}
	encode := core.ReportJSON
	if demo {
		encode = core.DemoReportJSON
	}
	data, err := encode(report)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

func writeTaskExportCSV(w io.Writer, rows []taskExportRow) error {
	csvWriter := csv.NewWriter(w)
	var record [6]string
	for i, col := range taskExportColumns {
		record[i] = neutralizeTaskCSVCell(col)
	}
	if err := csvWriter.Write(record[:]); err != nil {
		return err
	}
	for _, row := range rows {
		// Fill a local buffer at the writer boundary so CSV escaping never alters shared row data.
		record[0] = neutralizeTaskCSVCell(row.ID)
		record[1] = neutralizeTaskCSVCell(row.Status)
		record[2] = neutralizeTaskCSVCell(priorityString(row.Priority))
		record[3] = neutralizeTaskCSVCell(row.Type)
		record[4] = neutralizeTaskCSVCell(row.Assignee)
		record[5] = neutralizeTaskCSVCell(row.Title)
		if err := csvWriter.Write(record[:]); err != nil {
			return err
		}
	}
	csvWriter.Flush()
	return csvWriter.Error()
}

// neutralizeTaskCSVCell prefixes cells that spreadsheet programs may evaluate as formulas,
// including when a formula is hidden behind a leading tab or line break.
func neutralizeTaskCSVCell(cell string) string {
	if cell == "" {
		return cell
	}
	switch cell[0] {
	case '=', '+', '-', '@', '\t', '\r', '\n':
		return "'" + cell
	}
	return cell
}

var taskMarkdownEscaper = strings.NewReplacer(
	"\r\n", " ", "\n", " ", "\r", " ", "\u2028", " ", "\u2029", " ",
	`\`, `\\`, "|", `\|`, "`", "\\`", "[", `\[`, "]", `\]`,
	"*", `\*`, "_", `\_`, "~", `\~`, "<", "&lt;", ">", "&gt;", "&", "&amp;",
)

func needsMarkdownEscape(s string) bool {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\r', '\n', '\\', '|', '`', '[', ']', '*', '_', '~', '<', '>', '&':
			return true
		case 0xE2:
			if i+2 < len(s) && s[i+1] == 0x80 && (s[i+2] == 0xA8 || s[i+2] == 0xA9) {
				return true
			}
		}
	}
	return false
}

func writeMarkdownCell(bw *bufio.Writer, cell string) error {
	if !needsMarkdownEscape(cell) {
		_, err := bw.WriteString(cell)
		return err
	}
	_, err := taskMarkdownEscaper.WriteString(bw, cell)
	return err
}

func writeTaskExportMarkdown(w io.Writer, rows []taskExportRow) error {
	bw := bufio.NewWriterSize(w, 32<<10)
	if _, err := bw.WriteString("| id | status | priority | type | assignee | title |\n| --- | --- | --- | --- | --- | --- |\n"); err != nil {
		return err
	}
	for _, row := range rows {
		if _, err := bw.WriteString("| "); err != nil {
			return err
		}
		if err := writeMarkdownCell(bw, row.ID); err != nil {
			return err
		}
		if _, err := bw.WriteString(" | "); err != nil {
			return err
		}
		if err := writeMarkdownCell(bw, row.Status); err != nil {
			return err
		}
		if _, err := bw.WriteString(" | "); err != nil {
			return err
		}
		if err := writeMarkdownCell(bw, priorityString(row.Priority)); err != nil {
			return err
		}
		if _, err := bw.WriteString(" | "); err != nil {
			return err
		}
		if err := writeMarkdownCell(bw, row.Type); err != nil {
			return err
		}
		if _, err := bw.WriteString(" | "); err != nil {
			return err
		}
		if err := writeMarkdownCell(bw, row.Assignee); err != nil {
			return err
		}
		if _, err := bw.WriteString(" | "); err != nil {
			return err
		}
		if err := writeMarkdownCell(bw, row.Title); err != nil {
			return err
		}
		if _, err := bw.WriteString(" |\n"); err != nil {
			return err
		}
	}
	return bw.Flush()
}
