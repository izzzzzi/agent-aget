package cli

import (
	"errors"
	"path/filepath"
	"strings"
	"time"

	profilestore "github.com/izzzzzi/agent-aget/internal/profile"
	sessionstore "github.com/izzzzzi/agent-aget/internal/session"
	"github.com/izzzzzi/agent-aget/internal/state"
	"github.com/spf13/cobra"
)

// Keep the ownership check and session registration/removal in one critical section.
func lockProfileTransition(name string) (func(), error) {
	if err := profilestore.ValidateName(name); err != nil {
		return nil, err
	}
	return profilestore.LockState(filepath.Join(state.BaseDir(), "profile-locks", strings.ToLower(name)))
}

func checkProfileAvailable(cmd *cobra.Command, name string) error {
	sessions, err := sessionstore.NewRegistry(state.SessionsDir()).ListStrict()
	if err != nil {
		return writeError(cmd, "session_list_failed", err.Error(), nil)
	}
	for _, s := range sessions {
		if strings.EqualFold(s.Profile, name) {
			return writeError(cmd, "profile_in_use", "profile is already in use by session "+s.SID, map[string]any{"profile": name, "name": name, "sid": s.SID})
		}
	}
	return nil
}

func newProfileCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "profile",
		Short: "Manage persistent browser profiles",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return writeInvalidArgs(cmd, "profile subcommand required")
		},
	}
	configureAgentHelp(cmd)
	cmd.AddCommand(
		newProfileCreateCommand(),
		newProfileListCommand(),
		newProfileShowCommand(),
		newProfileDeleteCommand(),
		newProfileSaveCommand(),
		newProfileEncryptCommand(),
	)
	return cmd
}

func newProfileCreateCommand() *cobra.Command {
	var cookieInput string
	cmd := &cobra.Command{
		Use:   "create NAME",
		Short: "Create a persistent browser profile, optionally with cookies",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return writeInvalidArgs(cmd, "exactly one profile name is required")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			store := profilestore.NewStore(state.ProfileMetaPath())

			var err error
			if cookieInput != "" {
				err = profilestore.SeedCookies(name, cookieInput)
			} else {
				err = store.Create(name, false)
			}
			if err != nil {
				switch {
				case errors.Is(err, profilestore.ErrExists):
					return writeError(cmd, "profile_exists", "profile already exists: "+name, map[string]any{"name": name})
				case errors.Is(err, profilestore.ErrInvalidName):
					return writeError(cmd, "invalid_args", err.Error(), map[string]any{"name": name})
				case cookieInput != "":
					return writeError(cmd, "profile_cookie_failed", err.Error(), map[string]any{"name": name})
				default:
					return writeError(cmd, "profile_create_failed", err.Error(), map[string]any{"name": name})
				}
			}
			return writeJSON(cmd, map[string]any{
				"ok":               true,
				"name":             name,
				"cookies_imported": cookieInput != "",
				"path":             state.ProfileUserDataDir(name),
			})
		},
	}
	cmd.Flags().StringVar(&cookieInput, "cookies", "", "cookies to seed (file path for Netscape format, or inline name=value pairs)")
	configureAgentHelp(cmd)
	return cmd
}

func newProfileListCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List persistent browser profiles",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			store := profilestore.NewStore(state.ProfileMetaPath())
			records, err := store.List()
			if err != nil {
				return writeError(cmd, "profile_list_failed", err.Error(), nil)
			}

			// Enrich with whether a session is currently using each profile
			sessions, err := sessionstore.NewRegistry(state.SessionsDir()).ListStrict()
			if err != nil {
				return writeError(cmd, "session_list_failed", err.Error(), nil)
			}
			activeProfiles := map[string]bool{}
			if sessions != nil {
				for _, s := range sessions {
					if s.Profile != "" {
						activeProfiles[s.Profile] = true
					}
				}
			}

			type profileEntry struct {
				Name            string    `json:"name"`
				CreatedAt       time.Time `json:"created_at"`
				CookiesImported bool      `json:"cookies_imported"`
				Active          bool      `json:"active"`
			}
			entries := make([]profileEntry, 0, len(records))
			for _, r := range records {
				entries = append(entries, profileEntry{
					Name:            r.Name,
					CreatedAt:       r.CreatedAt,
					CookiesImported: r.CookiesImported,
					Active:          activeProfiles[r.Name],
				})
			}
			if entries == nil {
				entries = []profileEntry{}
			}
			return writeJSON(cmd, map[string]any{"ok": true, "profiles": entries})
		},
	}
	configureAgentHelp(cmd)
	return cmd
}

func newProfileShowCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "show NAME",
		Short: "Show details for a persistent browser profile",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return writeInvalidArgs(cmd, "exactly one profile name is required")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			store := profilestore.NewStore(state.ProfileMetaPath())
			rec, err := store.Get(name)
			if err != nil {
				if errors.Is(err, profilestore.ErrNotFound) {
					return writeError(cmd, "profile_not_found", "profile not found: "+name, map[string]any{"name": name})
				}
				return writeError(cmd, "profile_show_failed", err.Error(), map[string]any{"name": name})
			}

			sessions, err := sessionstore.NewRegistry(state.SessionsDir()).ListStrict()
			if err != nil {
				return writeError(cmd, "session_list_failed", err.Error(), nil)
			}
			active := false
			if sessions != nil {
				for _, s := range sessions {
					if s.Profile == name {
						active = true
						break
					}
				}
			}

			return writeJSON(cmd, map[string]any{
				"ok":               true,
				"name":             rec.Name,
				"created_at":       rec.CreatedAt,
				"cookies_imported": rec.CookiesImported,
				"active":           active,
				"path":             state.ProfileUserDataDir(name),
			})
		},
	}
	configureAgentHelp(cmd)
	return cmd
}

func newProfileDeleteCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "delete NAME",
		Short: "Delete a persistent browser profile and its data",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return writeInvalidArgs(cmd, "exactly one profile name is required")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			store := profilestore.NewStore(state.ProfileMetaPath())

			release, lockErr := lockProfileTransition(name)
			if lockErr != nil {
				return writeError(cmd, "profile_lock_failed", lockErr.Error(), nil)
			}
			defer release()
			if err := checkProfileAvailable(cmd, name); err != nil {
				return err
			}
			if _, err := store.Get(name); err != nil {
				if errors.Is(err, profilestore.ErrNotFound) {
					return writeError(cmd, "profile_not_found", "profile not found: "+name, map[string]any{"name": name})
				}
				return writeError(cmd, "profile_delete_failed", err.Error(), map[string]any{"name": name})
			}

			if err := store.Delete(name); err != nil {
				return writeError(cmd, "profile_delete_failed", err.Error(), map[string]any{"name": name})
			}

			return writeJSON(cmd, map[string]any{"ok": true, "name": name})
		},
	}
	configureAgentHelp(cmd)
	return cmd
}

func newProfileSaveCommand() *cobra.Command {
	var sid string
	cmd := &cobra.Command{
		Use:   "save NAME",
		Short: "Save browser session state (cookies + localStorage) to a profile",
		Long: `Connects to a running browser session, captures cookies and localStorage,
and saves them to a named profile. Future "aget open --profile NAME" calls
will restore both cookies and localStorage, enabling SPA authentication
that relies on localStorage tokens.`,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return writeInvalidArgs(cmd, "exactly one NAME argument is required")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]

			if err := profilestore.ValidateName(name); err != nil {
				return writeError(cmd, "invalid_args", err.Error(), map[string]any{"name": name})
			}

			// Validate sid
			if sid == "" {
				return writeInvalidArgs(cmd, "--sid is required")
			}

			// Look up session to get debug URL
			record, err := lookupSession(cmd, sid)
			if err != nil {
				return err
			}

			release, lockErr := lockProfileTransition(name)
			if lockErr != nil {
				return writeError(cmd, "profile_lock_failed", lockErr.Error(), nil)
			}
			defer release()
			// Collect cookies from the browser
			cookieFile := state.ProfileCookieFile(name)
			storageFile := state.ProfileStorageFile(name)

			cookiesSaved, storageSaved, err := saveBrowserState(record.DebugURL, name, record.TargetID, record.FrameID)
			if err != nil {
				return writeError(cmd, "save_failed", err.Error(), nil)
			}
			return writeJSON(cmd, map[string]any{
				"ok":            true,
				"name":          name,
				"cookies_saved": cookiesSaved,
				"storage_saved": storageSaved,
				"cookie_path":   cookieFile,
				"storage_path":  storageFile,
			})
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id to save state from")
	configureAgentHelp(cmd)
	return cmd
}

func newProfileEncryptCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "encrypt NAME", Short: "Encrypt exported cookies and localStorage with AGET_ENCRYPTION_KEY", Args: func(cmd *cobra.Command, args []string) error {
		if len(args) != 1 {
			return writeInvalidArgs(cmd, "exactly one profile name is required")
		}
		return nil
	}, RunE: func(cmd *cobra.Command, args []string) error {
		name := args[0]
		release, lockErr := lockProfileTransition(name)
		if lockErr != nil {
			return writeError(cmd, "profile_lock_failed", lockErr.Error(), nil)
		}
		defer release()
		err := profilestore.NewStore(state.ProfileMetaPath()).EncryptSidecars(name, state.ProfileCookieFile(name), state.ProfileStorageFile(name))
		if err != nil {
			return writeError(cmd, "profile_encrypt_failed", err.Error(), nil)
		}
		return writeJSON(cmd, map[string]any{"ok": true, "name": name, "encrypted": true})
	}}
	configureAgentHelp(cmd)
	return cmd
}
