package linestyle_test

import (
	"fmt"

	"github.com/tboock/hvv-anzeiger-go/internal/linestyle"
)

func ExampleFor() {
	style := linestyle.For("U3", "UBAHN")
	fmt.Printf("%s %s #%06x on #%06x\n", style.Token, style.Shape, style.Foreground, style.Background)

	// Unknown input falls back to the neutral style.
	fmt.Println(linestyle.For("<b>", "").Token)
	// Output:
	// u3 rectangle #090b0d on #f4c20d
	// neutral
}
