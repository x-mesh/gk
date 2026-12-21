package cli

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// pflag treats the first `backticked` word in a usage string as the flag's
// value name and prints it after the flag, even for a bool flag that takes no
// value. Users and agents copy that syntax from --help: "--create-remote gh"
// made gk push treat "gh" as the remote (toss-20261221-9140f65d).
func TestBoolFlagUsageHasNoValueName(t *testing.T) {
	check := func(path string, f *pflag.Flag, usage, source string) {
		if f.Value.Type() != "bool" {
			return
		}
		probe := *f
		probe.Usage = usage
		if name, _ := pflag.UnquoteUsage(&probe); name != "" {
			t.Errorf("%s --%s (%s): bool flag usage shows value name %q; drop the backticks", path, f.Name, source, name)
		}
	}

	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		path := c.CommandPath()
		visit := func(f *pflag.Flag) {
			check(path, f, f.Usage, "usage")
			if ko := easyFlagKO[path+" --"+f.Name]; ko != "" {
				check(path, f, ko, "easyFlagKO")
			}
		}
		c.LocalNonPersistentFlags().VisitAll(visit)
		c.PersistentFlags().VisitAll(visit)
		for _, child := range c.Commands() {
			walk(child)
		}
	}
	walk(rootCmd)

	rootCmd.PersistentFlags().VisitAll(func(f *pflag.Flag) {
		if ko := globalFlagKO[f.Name]; ko != "" {
			check("gk", f, ko, "globalFlagKO")
		}
	})
}

func TestPushHelpCreateRemoteTakesNoValue(t *testing.T) {
	cmd, _, err := rootCmd.Find([]string{"push"})
	if err != nil {
		t.Fatalf("find push: %v", err)
	}
	for _, line := range strings.Split(cmd.Flags().FlagUsages(), "\n") {
		if !strings.Contains(line, "--create-remote") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != "--create-remote" || fields[1] == "gh" {
			t.Errorf("help line must read \"--create-remote <description>\", got %q", line)
		}
		return
	}
	t.Fatal("push help has no --create-remote line")
}
