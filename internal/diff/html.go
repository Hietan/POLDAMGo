package diff

import (
	_ "embed"
	"html/template"
	"io"
)

//go:embed viewer.html
var viewer string

// html/template serializes the Report in a JavaScript expression context.
// Keep this value typed so trace-supplied strings cannot close the script.
func writeHTML(w io.Writer, r *Report) error {
	page, err := template.New("viewer").Parse(viewer)
	if err != nil {
		return err
	}
	summary := *r
	// Visible changes are already present in the hierarchy.
	summary.Changes = nil
	return page.Execute(w, &summary)
}
