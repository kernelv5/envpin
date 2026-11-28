package cli

import "github.com/spf13/cobra"

// `show` is both a command (list items, T10) and a parent for `show version` (T09).
// Subcommands register here so the two can be built independently.
var showSubRegistry []func() *cobra.Command

func registerShowSub(fn func() *cobra.Command) { showSubRegistry = append(showSubRegistry, fn) }

func addShowSubcommands(show *cobra.Command) {
	for _, fn := range showSubRegistry {
		show.AddCommand(fn())
	}
}

// `secrets` is owned by T10 (set/get/delete/history/rollback); T11 adds `secrets load|unload`.
var secretsSubRegistry []func() *cobra.Command

func registerSecretsSub(fn func() *cobra.Command) {
	secretsSubRegistry = append(secretsSubRegistry, fn)
}

func addSecretsSubcommands(secrets *cobra.Command) {
	for _, fn := range secretsSubRegistry {
		secrets.AddCommand(fn())
	}
}

// `server` runs the service (T06); `server rekey` (T06) and `server install` (T19) hang off it.
var serverSubRegistry []func() *cobra.Command

func registerServerSub(fn func() *cobra.Command) { serverSubRegistry = append(serverSubRegistry, fn) }

func addServerSubcommands(server *cobra.Command) {
	for _, fn := range serverSubRegistry {
		server.AddCommand(fn())
	}
}
