// The options of a call, and the help that lists them.
package output

import (
	"errors"
	"flag"
	"fmt"
	"io"
)

func (p *Printer) Parse(options *flag.FlagSet, arguments []string, help string) (rest []string, helped bool, err error) {
	options.SetOutput(io.Discard)
	for {
		err := options.Parse(arguments)
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(p.Out, help)
			return nil, true, nil
		}
		if err != nil {
			return nil, false, err
		}
		if options.NArg() == 0 {
			return rest, false, nil
		}
		// the flag package stops at the first argument that is no option
		rest = append(rest, options.Arg(0))
		arguments = options.Args()[1:]
	}
}
