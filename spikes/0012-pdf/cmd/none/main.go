// Command none shows the size without a PDF library.
package main

import "example.invalid/spike-pdf/layout"

func main() {
	layout.Main(func([]byte) (int, []layout.Glyph, error) { return 0, nil, nil })
}
