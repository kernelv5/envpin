package cli

import (
	"fmt"

	"github.com/kernelv5/envpin/internal/crypto"
	"github.com/spf13/cobra"
)

func init() { register(newGenerateCmd) }

func newGenerateCmd() *cobra.Command {
	var (
		length  int
		symbols bool
		save    string
	)
	cmd := &cobra.Command{
		Use:   "generate [--length 32] [--symbols] [--save KEY]",
		Short: "Generate a random password, optionally saving it as a secret",
		Long: `Generates a random password of 8 to 128 characters with letters and digits (add --symbols for
punctuation), using the system's secure random source.

With --save KEY the password is stored as the secret KEY (updating it if it exists, keeping its
tags, description and expiry) and is not printed.`,
		Example: `  ep generate
  ep generate --length 48 --symbols
  ep generate --save DB_PASSWORD`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if save != "" {
				if err := validateSecretKey(save); err != nil {
					return err
				}
			}
			pw, err := crypto.GeneratePassword(length, true, true, symbols)
			if err != nil {
				return err
			}
			if save == "" {
				if global.JSON {
					return printJSON(cmd, map[string]string{"password": pw})
				}
				_, err = fmt.Fprintln(cmd.OutOrStdout(), pw)
				return err
			}
			s, err := openSession(cmd)
			if err != nil {
				return err
			}
			ex, err := existingItem(s, save)
			if err != nil {
				return err
			}
			if ex != nil && ex.Type != "secret" {
				return fmt.Errorf("%q already exists as a %s, not a secret: choose another key", save, ex.Type)
			}
			it, _, err := putMerged(s, save, itemUpdate{Type: "secret", Value: pw}, ex)
			if err != nil {
				return err
			}
			if global.JSON {
				return printJSON(cmd, itemResult(*it))
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Saved generated secret %q (version %d) in workspace %q.\n", save, it.Version, s.Workspace)
			return err
		},
	}
	cmd.Flags().IntVar(&length, "length", 32, "password length (8-128)")
	cmd.Flags().BoolVar(&symbols, "symbols", false, "include symbols")
	cmd.Flags().StringVar(&save, "save", "", "store the password as this secret instead of printing it")
	return cmd
}
