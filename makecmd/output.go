package makecmd

import "goforj.dev/console"

// printMakerResult groups one completed operation with its actual files and follow-up commands.
func printMakerResult(action, subject string, details ...console.KeyValue) {
	console.Printf("  %s  %s\n\n%s\n", console.Style(action, console.ColorGreen, console.StyleBold),
		console.Style(subject, console.StyleBold), console.RenderKeyValues(details...))
}

// makerDetail indents the label inside the layout so wrapped values keep their alignment.
func makerDetail(label, value string) console.KeyValue {
	return console.KV("  "+label, value)
}
