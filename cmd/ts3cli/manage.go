package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"

	"ts3client/internal/crypto"
	"ts3client/storage"
	"ts3client/voice/audio"
)

const rootUsage = `ts3cli - Headless TeamSpeak 3 CLI client

Usage:
  ts3cli [connect-flags]                      Connect to a TS3 server (default persistent identity)
  ts3cli connect [connect-flags]              Same as above
  ts3cli devices                              List active OS audio capture & playback devices
  ts3cli [-config-dir <dir>] identity <cmd>   Manage local identities & TS3 .ini import/export
  ts3cli [-config-dir <dir>] bookmark <cmd>   Manage saved server bookmarks
  ts3cli [-config-dir <dir>] settings <cmd>   Inspect or modify application settings

Run "ts3cli <identity|bookmark|settings|connect> -h" for subcommand options.
Config directory precedence: -config-dir > TS3CLIENT_CONFIG_DIR > <exe dir>/data (fallback: OS user config dir/gots3client).`

func runDevicesCommand(stdout io.Writer) error {
	mgr, err := audio.NewDeviceManager()
	if err != nil {
		return err
	}
	defer mgr.Close()

	caps, capErr := mgr.ListCaptureDevices()
	plays, playErr := mgr.ListPlaybackDevices()

	fmt.Fprintln(stdout, "Capture devices (Microphone):")
	if capErr != nil {
		fmt.Fprintf(stdout, "  (unavailable: %v)\n", capErr)
	} else if len(caps) == 0 {
		fmt.Fprintln(stdout, "  (none)")
	} else {
		for i, d := range caps {
			defTag := ""
			if d.IsDefault {
				defTag = " [default]"
			}
			fmt.Fprintf(stdout, "  #%d  %s%s\n       id=%s\n", i, d.Name, defTag, d.ID)
		}
	}

	fmt.Fprintln(stdout, "Playback devices (Speaker/Headphone):")
	if playErr != nil {
		fmt.Fprintf(stdout, "  (unavailable: %v)\n", playErr)
	} else if len(plays) == 0 {
		fmt.Fprintln(stdout, "  (none)")
	} else {
		for i, d := range plays {
			defTag := ""
			if d.IsDefault {
				defTag = " [default]"
			}
			fmt.Fprintf(stdout, "  #%d  %s%s\n       id=%s\n", i, d.Name, defTag, d.ID)
		}
	}
	return nil
}

// extractLeadingConfigDir peels an optional leading "-config-dir <dir>" or "-config-dir=<dir>"
// from args before subcommand dispatch so the flag works either before or after a subcommand.
func extractLeadingConfigDir(args []string) (configDir string, rest []string, err error) {
	i := 0
	for i < len(args) {
		a := args[i]
		if a == "-config-dir" || a == "--config-dir" {
			if i+1 >= len(args) {
				return "", nil, fmt.Errorf("flag %s requires a value", a)
			}
			configDir = args[i+1]
			i += 2
			continue
		}
		if v, ok := strings.CutPrefix(a, "-config-dir="); ok {
			configDir = v
			i++
			continue
		}
		if v, ok := strings.CutPrefix(a, "--config-dir="); ok {
			configDir = v
			i++
			continue
		}
		break
	}
	return configDir, args[i:], nil
}

func runIdentityCommand(ctx context.Context, cfgDir string, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(stdout, `Usage: ts3cli identity <subcommand> [flags]

Subcommands:
  list                                  List stored identities
  create [-name N] [-nick N] [-level 8] [-default]
                                        Generate and store a new identity
  show <id|name>                        Show identity metadata (UID, security level, etc.)
  update <id|name> [-name N] [-nick N] [-phonetic N]
                                        Update identity profile metadata
  default <id|name>                     Set the default identity
  delete <id|name>                      Delete a stored identity
  import <path.ini> [-name N] [-nick N] [-default]
                                        Import an official TS3 .ini identity file
  export <id|name> <path.ini>           Export an identity to official TS3 .ini format
  mine <id|name> -level <target>        Increase Hashcash security level (Ctrl+C cancels safely)`)
		return nil
	}

	sub := strings.ToLower(args[0])
	subArgs := args[1:]

	switch sub {
	case "list", "ls":
		fs := flag.NewFlagSet("identity list", flag.ContinueOnError)
		fs.SetOutput(stderr)
		dirFlag := fs.String("config-dir", cfgDir, "Configuration directory override")
		if err := fs.Parse(subArgs); err != nil {
			return err
		}
		st, err := storage.Open(storage.Options{Dir: *dirFlag})
		if err != nil {
			return err
		}
		items, err := st.Identities.List()
		if err != nil {
			return err
		}
		if len(items) == 0 {
			fmt.Fprintf(stdout, "No identities stored in %s\n", st.Dir())
			return nil
		}
		for _, p := range items {
			mark := " "
			if p.IsDefault {
				mark = "*"
			}
			nickPart := ""
			if p.DefaultNickname != "" {
				nickPart = fmt.Sprintf(" nick=%q", p.DefaultNickname)
			}
			fmt.Fprintf(stdout, "%s %s  name=%q  uid=%s  level=%d%s\n", mark, p.ID, p.Name, p.UID, p.SecurityLevel, nickPart)
		}
		return nil

	case "create", "new":
		fs := flag.NewFlagSet("identity create", flag.ContinueOnError)
		fs.SetOutput(stderr)
		dirFlag := fs.String("config-dir", cfgDir, "Configuration directory override")
		name := fs.String("name", "", "Identity profile name")
		nick := fs.String("nick", "", "Default nickname for this identity")
		phonetic := fs.String("phonetic", "", "Phonetic nickname (optional)")
		level := fs.Int("level", 0, "Initial Hashcash security level (0 uses settings default)")
		setDef := fs.Bool("default", false, "Mark as default identity")
		if err := fs.Parse(subArgs); err != nil {
			return err
		}
		st, err := storage.Open(storage.Options{Dir: *dirFlag})
		if err != nil {
			return err
		}
		minLvl := *level
		if minLvl == 0 {
			if cfg, err := st.Settings.Load(); err == nil && cfg.DefaultMinSecurityLevel > 0 {
				minLvl = cfg.DefaultMinSecurityLevel
			}
		}
		prof, err := st.Identities.Create(ctx, storage.CreateIdentityOptions{
			Name:             *name,
			DefaultNickname:  *nick,
			PhoneticNickname: *phonetic,
			MinSecurityLevel: minLvl,
			SetDefault:       *setDef,
		})
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Created identity %s (%q) UID=%s level=%d default=%v\n",
			prof.ID, prof.Name, prof.UID, prof.SecurityLevel, prof.IsDefault)
		return nil

	case "show":
		fs := flag.NewFlagSet("identity show", flag.ContinueOnError)
		fs.SetOutput(stderr)
		dirFlag := fs.String("config-dir", cfgDir, "Configuration directory override")
		if err := fs.Parse(subArgs); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: ts3cli identity show <id|name>")
		}
		st, err := storage.Open(storage.Options{Dir: *dirFlag})
		if err != nil {
			return err
		}
		prof, err := st.Identities.Find(fs.Arg(0))
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "ID               : %s\n", prof.ID)
		fmt.Fprintf(stdout, "Name             : %s\n", prof.Name)
		fmt.Fprintf(stdout, "Default          : %v\n", prof.IsDefault)
		fmt.Fprintf(stdout, "UID              : %s\n", prof.UID)
		fmt.Fprintf(stdout, "SecurityLevel    : %d (offset=%d)\n", prof.SecurityLevel, prof.KeyOffset)
		if prof.DefaultNickname != "" {
			fmt.Fprintf(stdout, "DefaultNickname  : %s\n", prof.DefaultNickname)
		}
		if prof.PhoneticNickname != "" {
			fmt.Fprintf(stdout, "PhoneticNickname : %s\n", prof.PhoneticNickname)
		}
		fmt.Fprintf(stdout, "CreatedAt        : %s\n", prof.CreatedAt.Format("2006-01-02T15:04:05Z"))
		fmt.Fprintf(stdout, "UpdatedAt        : %s\n", prof.UpdatedAt.Format("2006-01-02T15:04:05Z"))
		return nil

	case "update", "rename":
		fs := flag.NewFlagSet("identity update", flag.ContinueOnError)
		fs.SetOutput(stderr)
		dirFlag := fs.String("config-dir", cfgDir, "Configuration directory override")
		name := fs.String("name", "", "New profile name")
		nick := fs.String("nick", "", "New default nickname")
		phonetic := fs.String("phonetic", "", "New phonetic nickname")
		target, flagArgs := splitPositionalAndFlags(subArgs, 1)
		if err := fs.Parse(flagArgs); err != nil {
			return err
		}
		pos := append(target, fs.Args()...)
		if len(pos) != 1 {
			return errors.New("usage: ts3cli identity update <id|name> [-name ...] [-nick ...] [-phonetic ...]")
		}
		st, err := storage.Open(storage.Options{Dir: *dirFlag})
		if err != nil {
			return err
		}
		prof, err := st.Identities.Find(pos[0])
		if err != nil {
			return err
		}
		var opts storage.UpdateIdentityOptions
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "name":
				v := *name
				opts.Name = &v
			case "nick":
				v := *nick
				opts.DefaultNickname = &v
			case "phonetic":
				v := *phonetic
				opts.PhoneticNickname = &v
			}
		})
		updated, err := st.Identities.Update(prof.ID, opts)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Updated identity %s (%q) nick=%q\n", updated.ID, updated.Name, updated.DefaultNickname)
		return nil

	case "default", "set-default":
		fs := flag.NewFlagSet("identity default", flag.ContinueOnError)
		fs.SetOutput(stderr)
		dirFlag := fs.String("config-dir", cfgDir, "Configuration directory override")
		target, flagArgs := splitPositionalAndFlags(subArgs, 1)
		if err := fs.Parse(flagArgs); err != nil {
			return err
		}
		pos := append(target, fs.Args()...)
		if len(pos) != 1 {
			return errors.New("usage: ts3cli identity default <id|name>")
		}
		st, err := storage.Open(storage.Options{Dir: *dirFlag})
		if err != nil {
			return err
		}
		prof, err := st.Identities.Find(pos[0])
		if err != nil {
			return err
		}
		if err := st.Identities.SetDefault(prof.ID); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Default identity set to %s (%q) UID=%s\n", prof.ID, prof.Name, prof.UID)
		return nil

	case "delete", "rm":
		fs := flag.NewFlagSet("identity delete", flag.ContinueOnError)
		fs.SetOutput(stderr)
		dirFlag := fs.String("config-dir", cfgDir, "Configuration directory override")
		target, flagArgs := splitPositionalAndFlags(subArgs, 1)
		if err := fs.Parse(flagArgs); err != nil {
			return err
		}
		pos := append(target, fs.Args()...)
		if len(pos) != 1 {
			return errors.New("usage: ts3cli identity delete <id|name>")
		}
		st, err := storage.Open(storage.Options{Dir: *dirFlag})
		if err != nil {
			return err
		}
		prof, err := st.Identities.Find(pos[0])
		if err != nil {
			return err
		}
		if err := st.Identities.Delete(prof.ID); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Deleted identity %s (%q)\n", prof.ID, prof.Name)
		return nil

	case "import":
		fs := flag.NewFlagSet("identity import", flag.ContinueOnError)
		fs.SetOutput(stderr)
		dirFlag := fs.String("config-dir", cfgDir, "Configuration directory override")
		name := fs.String("name", "", "Override profile name")
		nick := fs.String("nick", "", "Override default nickname")
		setDef := fs.Bool("default", false, "Mark imported identity as default")
		target, flagArgs := splitPositionalAndFlags(subArgs, 1)
		if err := fs.Parse(flagArgs); err != nil {
			return err
		}
		pos := append(target, fs.Args()...)
		if len(pos) != 1 {
			return errors.New("usage: ts3cli identity import <path.ini> [-name ...] [-nick ...] [-default]")
		}
		st, err := storage.Open(storage.Options{Dir: *dirFlag})
		if err != nil {
			return err
		}
		prof, err := st.Identities.ImportTS3INIFile(pos[0], storage.ImportIdentityOptions{
			Name:            *name,
			DefaultNickname: *nick,
			SetDefault:      *setDef,
		})
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Imported identity %s (%q) UID=%s level=%d default=%v\n",
			prof.ID, prof.Name, prof.UID, prof.SecurityLevel, prof.IsDefault)
		return nil

	case "export":
		fs := flag.NewFlagSet("identity export", flag.ContinueOnError)
		fs.SetOutput(stderr)
		dirFlag := fs.String("config-dir", cfgDir, "Configuration directory override")
		target, flagArgs := splitPositionalAndFlags(subArgs, 2)
		if err := fs.Parse(flagArgs); err != nil {
			return err
		}
		pos := append(target, fs.Args()...)
		if len(pos) != 2 {
			return errors.New("usage: ts3cli identity export <id|name> <path.ini>")
		}
		st, err := storage.Open(storage.Options{Dir: *dirFlag})
		if err != nil {
			return err
		}
		prof, err := st.Identities.Find(pos[0])
		if err != nil {
			return err
		}
		if err := st.Identities.ExportTS3INIFile(prof.ID, pos[1]); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Exported identity %s (%q) UID=%s to %s\n", prof.ID, prof.Name, prof.UID, pos[1])
		return nil

	case "mine", "improve":
		fs := flag.NewFlagSet("identity mine", flag.ContinueOnError)
		fs.SetOutput(stderr)
		dirFlag := fs.String("config-dir", cfgDir, "Configuration directory override")
		level := fs.Int("level", 0, "Target Hashcash security level (required)")
		target, flagArgs := splitPositionalAndFlags(subArgs, 1)
		if err := fs.Parse(flagArgs); err != nil {
			return err
		}
		pos := append(target, fs.Args()...)
		if len(pos) != 1 || *level <= 0 {
			return errors.New("usage: ts3cli identity mine <id|name> -level <target>")
		}
		st, err := storage.Open(storage.Options{Dir: *dirFlag})
		if err != nil {
			return err
		}
		prof, err := st.Identities.Find(pos[0])
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Mining identity %q (UID=%s) from level %d to target %d...\n",
			prof.Name, prof.UID, prof.SecurityLevel, *level)
		updated, mineErr := st.Identities.ImproveSecurityLevel(ctx, prof.ID, *level, func(p crypto.MineProgress) {
			if p.Improved {
				fmt.Fprintf(stdout, "  [level %d/%d] offset=%d attempts=%d elapsed=%s\n",
					p.CurrentLevel, p.TargetLevel, p.KeyOffset, p.Attempts, p.Elapsed.Round(1000000))
			}
		})
		if mineErr != nil {
			if errors.Is(mineErr, context.Canceled) || errors.Is(mineErr, context.DeadlineExceeded) {
				fmt.Fprintf(stdout, "Mining cancelled; saved best level=%d (offset=%d)\n",
					updated.SecurityLevel, updated.KeyOffset)
				return mineErr
			}
			return mineErr
		}
		fmt.Fprintf(stdout, "Completed! Identity %q now at security level %d (offset=%d)\n",
			updated.Name, updated.SecurityLevel, updated.KeyOffset)
		return nil

	default:
		return fmt.Errorf("unknown identity subcommand %q (try: ts3cli identity -h)", sub)
	}
}

func runBookmarkCommand(_ context.Context, cfgDir string, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(stdout, `Usage: ts3cli bookmark <subcommand> [flags]

Subcommands:
  list                                  List saved server bookmarks
  add -name N -host H [-port 9987] [-nick N] [-identity ID|NAME]
      [-password P] [-channel C] [-channel-password P] [-token T]
      [-auto-subscribe=true] [-notes ...]
                                        Add a new bookmark
  show <id|name>                        Show bookmark details (secrets masked)
  edit <id|name> [fields...]            Edit an existing bookmark
  delete <id|name>                      Delete a bookmark`)
		return nil
	}

	sub := strings.ToLower(args[0])
	subArgs := args[1:]

	switch sub {
	case "list", "ls":
		fs := flag.NewFlagSet("bookmark list", flag.ContinueOnError)
		fs.SetOutput(stderr)
		dirFlag := fs.String("config-dir", cfgDir, "Configuration directory override")
		if err := fs.Parse(subArgs); err != nil {
			return err
		}
		st, err := storage.Open(storage.Options{Dir: *dirFlag})
		if err != nil {
			return err
		}
		items, err := st.Bookmarks.List()
		if err != nil {
			return err
		}
		if len(items) == 0 {
			fmt.Fprintf(stdout, "No bookmarks stored in %s\n", st.Dir())
			return nil
		}
		for _, b := range items {
			idLabel := b.IdentityID
			if idLabel == "" {
				idLabel = "(default)"
			}
			fmt.Fprintf(stdout, "%s  name=%q  addr=%s  nick=%q  identity=%s  autoSub=%v\n",
				b.ID, b.Name, b.Address(), b.Nickname, idLabel, b.AutoSubscribeAll)
		}
		return nil

	case "add", "create":
		fs := flag.NewFlagSet("bookmark add", flag.ContinueOnError)
		fs.SetOutput(stderr)
		dirFlag := fs.String("config-dir", cfgDir, "Configuration directory override")
		name := fs.String("name", "", "Bookmark display name (required)")
		host := fs.String("host", "", "Server hostname or host:port (required)")
		port := fs.Uint("port", 0, "Server UDP port (default 9987)")
		serverPw := fs.String("password", "", "Server password (optional)")
		channel := fs.String("channel", "", "Default channel path or /<id> (optional)")
		channelPw := fs.String("channel-password", "", "Default channel password (optional)")
		identityRef := fs.String("identity", "", "Bound identity ID or name (optional; empty uses default)")
		nick := fs.String("nick", "", "Nickname override for this server (optional)")
		token := fs.String("token", "", "Default privilege key / token (optional)")
		autoSub := fs.Bool("auto-subscribe", true, "Automatically subscribe to all channels")
		notes := fs.String("notes", "", "Optional bookmark notes")
		if err := fs.Parse(subArgs); err != nil {
			return err
		}
		if *port > 65535 {
			return fmt.Errorf("invalid port %d", *port)
		}
		st, err := storage.Open(storage.Options{Dir: *dirFlag})
		if err != nil {
			return err
		}
		boundID := ""
		if strings.TrimSpace(*identityRef) != "" {
			prof, err := st.Identities.Find(*identityRef)
			if err != nil {
				return fmt.Errorf("resolve identity %q: %w", *identityRef, err)
			}
			boundID = prof.ID
		}
		created, err := st.Bookmarks.Create(storage.Bookmark{
			Name:             *name,
			Host:             *host,
			Port:             uint16(*port),
			ServerPassword:   *serverPw,
			DefaultChannel:   *channel,
			ChannelPassword:  *channelPw,
			IdentityID:       boundID,
			Nickname:         *nick,
			DefaultToken:     *token,
			AutoSubscribeAll: *autoSub,
			Notes:            *notes,
		})
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Added bookmark %s (%q) -> %s\n", created.ID, created.Name, created.Address())
		return nil

	case "show":
		fs := flag.NewFlagSet("bookmark show", flag.ContinueOnError)
		fs.SetOutput(stderr)
		dirFlag := fs.String("config-dir", cfgDir, "Configuration directory override")
		target, flagArgs := splitPositionalAndFlags(subArgs, 1)
		if err := fs.Parse(flagArgs); err != nil {
			return err
		}
		pos := append(target, fs.Args()...)
		if len(pos) != 1 {
			return errors.New("usage: ts3cli bookmark show <id|name>")
		}
		st, err := storage.Open(storage.Options{Dir: *dirFlag})
		if err != nil {
			return err
		}
		b, err := st.Bookmarks.Find(pos[0])
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "ID               : %s\n", b.ID)
		fmt.Fprintf(stdout, "Name             : %s\n", b.Name)
		fmt.Fprintf(stdout, "Address          : %s\n", b.Address())
		fmt.Fprintf(stdout, "ServerPassword   : %s\n", maskSecret(b.ServerPassword))
		fmt.Fprintf(stdout, "DefaultChannel   : %s\n", b.DefaultChannel)
		fmt.Fprintf(stdout, "ChannelPassword  : %s\n", maskSecret(b.ChannelPassword))
		fmt.Fprintf(stdout, "IdentityID       : %s\n", emptyOr(b.IdentityID, "(default)"))
		fmt.Fprintf(stdout, "Nickname         : %s\n", b.Nickname)
		fmt.Fprintf(stdout, "DefaultToken     : %s\n", maskSecret(b.DefaultToken))
		fmt.Fprintf(stdout, "AutoSubscribeAll : %v\n", b.AutoSubscribeAll)
		if b.Notes != "" {
			fmt.Fprintf(stdout, "Notes            : %s\n", b.Notes)
		}
		if b.LastConnectedAt != nil {
			fmt.Fprintf(stdout, "LastConnectedAt  : %s\n", b.LastConnectedAt.Format("2006-01-02T15:04:05Z"))
		}
		return nil

	case "edit", "update":
		fs := flag.NewFlagSet("bookmark edit", flag.ContinueOnError)
		fs.SetOutput(stderr)
		dirFlag := fs.String("config-dir", cfgDir, "Configuration directory override")
		name := fs.String("name", "", "New bookmark name")
		host := fs.String("host", "", "New server host")
		port := fs.Uint("port", 0, "New server port")
		serverPw := fs.String("password", "", "New server password")
		channel := fs.String("channel", "", "New default channel")
		channelPw := fs.String("channel-password", "", "New channel password")
		identityRef := fs.String("identity", "", "Bound identity ID or name (empty clears binding)")
		nick := fs.String("nick", "", "New nickname")
		token := fs.String("token", "", "New default token")
		autoSub := fs.Bool("auto-subscribe", true, "Automatically subscribe to all channels")
		notes := fs.String("notes", "", "New notes")
		target, flagArgs := splitPositionalAndFlags(subArgs, 1)
		if err := fs.Parse(flagArgs); err != nil {
			return err
		}
		pos := append(target, fs.Args()...)
		if len(pos) != 1 {
			return errors.New("usage: ts3cli bookmark edit <id|name> [flags]")
		}
		st, err := storage.Open(storage.Options{Dir: *dirFlag})
		if err != nil {
			return err
		}
		cur, err := st.Bookmarks.Find(pos[0])
		if err != nil {
			return err
		}
		var visitErr error
		fs.Visit(func(f *flag.Flag) {
			if visitErr != nil {
				return
			}
			switch f.Name {
			case "name":
				cur.Name = *name
			case "host":
				cur.Host = *host
			case "port":
				if *port == 0 || *port > 65535 {
					visitErr = fmt.Errorf("invalid port %d", *port)
					return
				}
				cur.Port = uint16(*port)
			case "password":
				cur.ServerPassword = *serverPw
			case "channel":
				cur.DefaultChannel = *channel
			case "channel-password":
				cur.ChannelPassword = *channelPw
			case "identity":
				if strings.TrimSpace(*identityRef) == "" {
					cur.IdentityID = ""
				} else {
					prof, err := st.Identities.Find(*identityRef)
					if err != nil {
						visitErr = fmt.Errorf("resolve identity %q: %w", *identityRef, err)
						return
					}
					cur.IdentityID = prof.ID
				}
			case "nick":
				cur.Nickname = *nick
			case "token":
				cur.DefaultToken = *token
			case "auto-subscribe":
				cur.AutoSubscribeAll = *autoSub
			case "notes":
				cur.Notes = *notes
			}
		})
		if visitErr != nil {
			return visitErr
		}
		updated, err := st.Bookmarks.Update(cur)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Updated bookmark %s (%q) -> %s\n", updated.ID, updated.Name, updated.Address())
		return nil

	case "delete", "rm":
		fs := flag.NewFlagSet("bookmark delete", flag.ContinueOnError)
		fs.SetOutput(stderr)
		dirFlag := fs.String("config-dir", cfgDir, "Configuration directory override")
		target, flagArgs := splitPositionalAndFlags(subArgs, 1)
		if err := fs.Parse(flagArgs); err != nil {
			return err
		}
		pos := append(target, fs.Args()...)
		if len(pos) != 1 {
			return errors.New("usage: ts3cli bookmark delete <id|name>")
		}
		st, err := storage.Open(storage.Options{Dir: *dirFlag})
		if err != nil {
			return err
		}
		b, err := st.Bookmarks.Find(pos[0])
		if err != nil {
			return err
		}
		if err := st.Bookmarks.Delete(b.ID); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Deleted bookmark %s (%q)\n", b.ID, b.Name)
		return nil

	default:
		return fmt.Errorf("unknown bookmark subcommand %q (try: ts3cli bookmark -h)", sub)
	}
}

func runSettingsCommand(_ context.Context, cfgDir string, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(stdout, `Usage: ts3cli settings <subcommand> [flags]

Subcommands:
  show                                  Display current settings (JSON)
  set <key> <value>                     Update a setting key
  user-volume set <uid> <volume>        Save per-user volume multiplier (0.0..4.0)
  user-volume delete <uid>              Remove per-user volume override
  reset                                 Restore all settings to defaults

Supported keys for "settings set":
  audio.input_device, audio.output_device, audio.capture_mode (vad|ptt|continuous),
  audio.vad_mode (auto|manual), audio.vad_sensitivity (0..1),
  audio.vad_threshold_db, audio.vad_hangover_ms,
  audio.noise_suppression (off|low|medium|high), audio.input_gain_db (-24..24),
  audio.speech_dsp_enabled (true|false), audio.master_volume,
  hotkeys.push_to_talk, hotkeys.toggle_input_mute, hotkeys.toggle_output_mute,
  hotkeys.whisper, hotkeys.custom.<action>,
  logging.level (error|warn|info|debug), logging.debug_packets, logging.file_path,
  default_min_security_level`)
		return nil
	}

	sub := strings.ToLower(args[0])
	subArgs := args[1:]

	switch sub {
	case "show":
		fs := flag.NewFlagSet("settings show", flag.ContinueOnError)
		fs.SetOutput(stderr)
		dirFlag := fs.String("config-dir", cfgDir, "Configuration directory override")
		if err := fs.Parse(subArgs); err != nil {
			return err
		}
		st, err := storage.Open(storage.Options{Dir: *dirFlag})
		if err != nil {
			return err
		}
		cfg, err := st.Settings.Load()
		if err != nil {
			return err
		}
		raw, err := json.MarshalIndent(cfg, "", "  ")
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "# config_dir=%s\n%s\n", st.Dir(), string(raw))
		return nil

	case "set":
		fs := flag.NewFlagSet("settings set", flag.ContinueOnError)
		fs.SetOutput(stderr)
		dirFlag := fs.String("config-dir", cfgDir, "Configuration directory override")
		target, flagArgs := splitPositionalAndFlags(subArgs, 2)
		if err := fs.Parse(flagArgs); err != nil {
			return err
		}
		pos := append(target, fs.Args()...)
		if len(pos) != 2 {
			return errors.New("usage: ts3cli settings set <key> <value>")
		}
		st, err := storage.Open(storage.Options{Dir: *dirFlag})
		if err != nil {
			return err
		}
		key, val := pos[0], pos[1]
		if _, err := st.Settings.Update(func(cfg *storage.Settings) error {
			return applySettingKeyValue(cfg, key, val)
		}); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Updated %s = %s\n", key, val)
		return nil

	case "user-volume":
		fs := flag.NewFlagSet("settings user-volume", flag.ContinueOnError)
		fs.SetOutput(stderr)
		dirFlag := fs.String("config-dir", cfgDir, "Configuration directory override")
		target, flagArgs := splitPositionalAndFlags(subArgs, 3)
		if err := fs.Parse(flagArgs); err != nil {
			return err
		}
		pos := append(target, fs.Args()...)
		if len(pos) < 2 {
			return errors.New("usage: ts3cli settings user-volume <set <uid> <volume> | delete <uid>>")
		}
		st, err := storage.Open(storage.Options{Dir: *dirFlag})
		if err != nil {
			return err
		}
		switch strings.ToLower(pos[0]) {
		case "set":
			if len(pos) != 3 {
				return errors.New("usage: ts3cli settings user-volume set <uid> <volume>")
			}
			vol, err := strconv.ParseFloat(pos[2], 64)
			if err != nil {
				return fmt.Errorf("invalid volume %q: %w", pos[2], err)
			}
			if _, err := st.Settings.SetUserVolume(pos[1], vol); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "Set volume for %s = %.2f\n", pos[1], vol)
			return nil
		case "delete", "rm":
			if len(pos) != 2 {
				return errors.New("usage: ts3cli settings user-volume delete <uid>")
			}
			if _, err := st.Settings.DeleteUserVolume(pos[1]); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "Deleted volume override for %s\n", pos[1])
			return nil
		default:
			return fmt.Errorf("unknown user-volume action %q", pos[0])
		}

	case "reset":
		fs := flag.NewFlagSet("settings reset", flag.ContinueOnError)
		fs.SetOutput(stderr)
		dirFlag := fs.String("config-dir", cfgDir, "Configuration directory override")
		if err := fs.Parse(subArgs); err != nil {
			return err
		}
		st, err := storage.Open(storage.Options{Dir: *dirFlag})
		if err != nil {
			return err
		}
		if _, err := st.Settings.Reset(); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "Settings reset to defaults.")
		return nil

	default:
		return fmt.Errorf("unknown settings subcommand %q (try: ts3cli settings -h)", sub)
	}
}

func applySettingKeyValue(cfg *storage.Settings, key, val string) error {
	k := strings.ToLower(strings.TrimSpace(key))
	if action, ok := strings.CutPrefix(k, "hotkeys.custom."); ok {
		if action == "" {
			return fmt.Errorf("empty custom hotkey action")
		}
		if val == "" {
			delete(cfg.Hotkeys.Custom, action)
		} else {
			cfg.Hotkeys.Custom[action] = val
		}
		return nil
	}
	switch k {
	case "audio.input_device":
		cfg.Audio.InputDevice = val
	case "audio.output_device":
		cfg.Audio.OutputDevice = val
	case "audio.capture_mode":
		cfg.Audio.CaptureMode = storage.CaptureMode(val)
	case "audio.vad_mode":
		cfg.Audio.VADMode = storage.VADMode(val)
	case "audio.vad_sensitivity":
		v, err := strconv.ParseFloat(val, 64)
		if err != nil {
			return fmt.Errorf("parse float %q: %w", val, err)
		}
		cfg.Audio.VADSensitivity = v
	case "audio.vad_threshold_db":
		v, err := strconv.ParseFloat(val, 64)
		if err != nil {
			return fmt.Errorf("parse float %q: %w", val, err)
		}
		cfg.Audio.VADThresholdDB = v
	case "audio.vad_hangover_ms":
		v, err := strconv.Atoi(val)
		if err != nil {
			return fmt.Errorf("parse int %q: %w", val, err)
		}
		cfg.Audio.VADHangoverMs = v
	case "audio.noise_suppression":
		cfg.Audio.NoiseSuppression = storage.NoiseSuppressionLevel(val)
	case "audio.input_gain_db":
		v, err := strconv.ParseFloat(val, 64)
		if err != nil {
			return fmt.Errorf("parse float %q: %w", val, err)
		}
		cfg.Audio.InputGainDB = v
	case "audio.speech_dsp_enabled":
		v, err := strconv.ParseBool(val)
		if err != nil {
			return fmt.Errorf("parse bool %q: %w", val, err)
		}
		cfg.Audio.SpeechDSPEnabled = v
	case "audio.master_volume":
		v, err := strconv.ParseFloat(val, 64)
		if err != nil {
			return fmt.Errorf("parse float %q: %w", val, err)
		}
		cfg.Audio.MasterVolume = v
	case "hotkeys.push_to_talk":
		cfg.Hotkeys.PushToTalk = val
	case "hotkeys.toggle_input_mute":
		cfg.Hotkeys.ToggleInputMute = val
	case "hotkeys.toggle_output_mute":
		cfg.Hotkeys.ToggleOutputMute = val
	case "hotkeys.whisper":
		cfg.Hotkeys.Whisper = val
	case "logging.level":
		cfg.Logging.Level = val
	case "logging.debug_packets":
		v, err := strconv.ParseBool(val)
		if err != nil {
			return fmt.Errorf("parse bool %q: %w", val, err)
		}
		cfg.Logging.DebugPackets = v
	case "logging.file_path":
		cfg.Logging.FilePath = val
	case "default_min_security_level":
		v, err := strconv.Atoi(val)
		if err != nil {
			return fmt.Errorf("parse int %q: %w", val, err)
		}
		cfg.DefaultMinSecurityLevel = v
	default:
		return fmt.Errorf("unknown setting key %q", key)
	}
	return nil
}

// splitPositionalAndFlags allows placing positional args before flags (e.g. "identity mine Default -level 12")
// while Go's stdlib flag.FlagSet stops parsing flags at the first non-flag argument.
func splitPositionalAndFlags(args []string, maxPositional int) (positional []string, flagArgs []string) {
	for i, a := range args {
		if strings.HasPrefix(a, "-") || len(positional) >= maxPositional {
			return positional, args[i:]
		}
		positional = append(positional, a)
	}
	return positional, nil
}

func maskSecret(s string) string {
	if s == "" {
		return "(empty)"
	}
	return "**** (set)"
}

func emptyOr(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}
