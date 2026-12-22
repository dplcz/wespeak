package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"ts3client/service"
)

func handleGroupsCommand(ctx context.Context, app *service.App) (string, error) {
	snap, err := app.Channel.GetTree(ctx, service.GetChannelTreeReq{})
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("Server Groups:\n")
	for _, g := range snap.ServerGroups {
		fmt.Fprintf(&b, "  [%d] %s (type=%s, permanent=%v)\n", g.ID, g.Name, emptyOr(g.GroupType, "unknown"), g.IsPermanent)
	}
	b.WriteString("Channel Groups:\n")
	for _, g := range snap.ChannelGroups {
		fmt.Fprintf(&b, "  [%d] %s (type=%s, permanent=%v)\n", g.ID, g.Name, emptyOr(g.GroupType, "unknown"), g.IsPermanent)
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

func parseClientTarget(tok string) (dbID uint64, clID uint16, name string, err error) {
	if raw, ok := strings.CutPrefix(strings.ToLower(tok), "dbid:"); ok {
		parsed, perr := strconv.ParseUint(raw, 10, 64)
		if perr != nil || parsed == 0 {
			return 0, 0, "", fmt.Errorf("invalid dbid %q", tok)
		}
		return parsed, 0, "", nil
	}
	if id, perr := strconv.ParseUint(tok, 10, 16); perr == nil && id > 0 {
		return 0, uint16(id), "", nil
	}
	return 0, 0, tok, nil
}

func handleServerGroupAssign(ctx context.Context, app *service.App, rest string, add bool) (string, error) {
	targetTok, sgTok := cutFirstArg(rest)
	if targetTok == "" || sgTok == "" {
		cmd := "/sgadd"
		if !add {
			cmd = "/sgdel"
		}
		return "", fmt.Errorf("usage: %s <clid|nick|dbid:N> <sgid>", cmd)
	}
	dbID, clID, name, err := parseClientTarget(targetTok)
	if err != nil {
		return "", err
	}
	sgID, err := strconv.ParseUint(sgTok, 10, 64)
	if err != nil || sgID == 0 {
		return "", fmt.Errorf("invalid serverGroupId %q", sgTok)
	}
	req := service.SetClientServerGroupReq{
		ClientDatabaseID: dbID,
		TargetClientID:   clID,
		TargetClientName: name,
		ServerGroupID:    sgID,
	}
	if add {
		if _, err := app.Channel.AddClientToServerGroup(ctx, req); err != nil {
			return "", err
		}
		return fmt.Sprintf("Added %s to server group #%d.", targetTok, sgID), nil
	}
	if _, err := app.Channel.RemoveClientFromServerGroup(ctx, req); err != nil {
		return "", err
	}
	return fmt.Sprintf("Removed %s from server group #%d.", targetTok, sgID), nil
}

func handleChannelGroupAssign(ctx context.Context, app *service.App, rest string) (string, error) {
	args := splitArgs(rest)
	if len(args) < 2 {
		return "", fmt.Errorf("usage: /cgset <clid|nick|dbid:N> <cgid> [cid]")
	}
	dbID, clID, name, err := parseClientTarget(args[0])
	if err != nil {
		return "", err
	}
	cgID, err := strconv.ParseUint(args[1], 10, 64)
	if err != nil || cgID == 0 {
		return "", fmt.Errorf("invalid channelGroupId %q", args[1])
	}
	var chID uint64
	if len(args) >= 3 {
		chID, err = strconv.ParseUint(args[2], 10, 64)
		if err != nil || chID == 0 {
			return "", fmt.Errorf("invalid channelId %q", args[2])
		}
	}
	if _, err := app.Channel.SetClientChannelGroup(ctx, service.SetClientChannelGroupReq{
		ClientDatabaseID: dbID,
		TargetClientID:   clID,
		TargetClientName: name,
		ChannelGroupID:   cgID,
		ChannelID:        chID,
	}); err != nil {
		return "", err
	}
	return fmt.Sprintf("Set channel group #%d for %s.", cgID, args[0]), nil
}

func handleTokenListCommand(ctx context.Context, app *service.App) (string, error) {
	resp, err := app.Connection.ListPrivilegeKeys(ctx, service.ListPrivilegeKeysReq{})
	if err != nil {
		return "", err
	}
	if len(resp.Keys) == 0 {
		return "No unused privilege keys.", nil
	}
	var b strings.Builder
	for _, k := range resp.Keys {
		target := fmt.Sprintf("group=#%d(%s)", k.GroupID, emptyOr(k.GroupName, "?"))
		if k.Type == "channel_group" {
			target += fmt.Sprintf(" ch=#%d(%s)", k.ChannelID, emptyOr(k.ChannelName, "?"))
		}
		ts := ""
		if k.CreatedUnix > 0 {
			ts = time.Unix(k.CreatedUnix, 0).Local().Format("2006-01-02 15:04")
		}
		fmt.Fprintf(&b, "%s  type=%s  %s  created=%s", k.Token, k.Type, target, emptyOr(ts, "-"))
		if k.Description != "" {
			fmt.Fprintf(&b, "  desc=%q", k.Description)
		}
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

func handleTokenAddCommand(ctx context.Context, app *service.App, rest string) (string, error) {
	args := splitArgs(rest)
	if len(args) < 2 {
		return "", fmt.Errorf("usage: /tokenadd <server|channel> <groupId> [channelId] [description]")
	}
	kind := strings.ToLower(args[0])
	var tokType string
	switch kind {
	case "server", "server_group", "sg":
		tokType = "server_group"
	case "channel", "channel_group", "cg":
		tokType = "channel_group"
	default:
		return "", fmt.Errorf("invalid key type %q (want server|channel)", args[0])
	}
	groupID, err := strconv.ParseUint(args[1], 10, 64)
	if err != nil || groupID == 0 {
		return "", fmt.Errorf("invalid groupId %q", args[1])
	}
	var chID uint64
	var desc string
	if tokType == "channel_group" {
		if len(args) < 3 {
			return "", fmt.Errorf("usage: /tokenadd channel <groupId> <channelId> [description]")
		}
		chID, err = strconv.ParseUint(args[2], 10, 64)
		if err != nil || chID == 0 {
			return "", fmt.Errorf("invalid channelId %q", args[2])
		}
		if len(args) >= 4 {
			desc = strings.Join(args[3:], " ")
		}
	} else if len(args) >= 3 {
		desc = strings.Join(args[2:], " ")
	}
	resp, err := app.Connection.CreatePrivilegeKey(ctx, service.CreatePrivilegeKeyReq{
		Type:        tokType,
		GroupID:     groupID,
		ChannelID:   chID,
		Description: desc,
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Created privilege key: %s", resp.Token), nil
}

func handleTokenDelCommand(ctx context.Context, app *service.App, rest string) (string, error) {
	tok := strings.TrimSpace(rest)
	if tok == "" {
		return "", fmt.Errorf("usage: /tokendel <token>")
	}
	if _, err := app.Connection.DeletePrivilegeKey(ctx, service.DeletePrivilegeKeyReq{Token: tok}); err != nil {
		return "", err
	}
	return "Privilege key deleted.", nil
}

func handleServerEditCommand(ctx context.Context, app *service.App, rest string) (string, error) {
	field, val := cutFirstArg(rest)
	if field == "" {
		return "", fmt.Errorf("usage: /serveredit <name|welcome|hostmsg|hostmode|pw|max|seclevel> <value>")
	}
	req := service.EditServerReq{}
	switch strings.ToLower(field) {
	case "name":
		req.Name = &val
	case "welcome", "welcomemessage":
		req.WelcomeMessage = &val
	case "hostmsg", "hostmessage":
		req.HostMessage = &val
	case "hostmode", "hostmessagemode":
		req.HostMessageMode = &val
	case "pw", "password":
		req.Password = &val
	case "max", "maxclients":
		n, err := strconv.ParseUint(val, 10, 16)
		if err != nil || n == 0 {
			return "", fmt.Errorf("invalid maxclients %q", val)
		}
		v := uint16(n)
		req.MaxClients = &v
	case "seclevel", "securitylevel":
		n, err := strconv.ParseUint(val, 10, 8)
		if err != nil {
			return "", fmt.Errorf("invalid security level %q", val)
		}
		v := uint8(n)
		req.NeededIdentitySecurityLevel = &v
	default:
		return "", fmt.Errorf("unknown server field %q", field)
	}
	info, err := app.Connection.EditServer(ctx, req)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Updated server %q (%s).", info.Server.Name, field), nil
}

func handleBanListCommand(ctx context.Context, app *service.App) (string, error) {
	resp, err := app.Connection.ListBans(ctx, service.ListBansReq{})
	if err != nil {
		return "", err
	}
	if len(resp.Bans) == 0 {
		return "No active bans.", nil
	}
	var b strings.Builder
	for _, ban := range resp.Bans {
		dur := "permanent"
		if ban.DurationSec > 0 {
			dur = fmt.Sprintf("%ds", ban.DurationSec)
		}
		fmt.Fprintf(&b, "#%d  ip=%s  name=%s  uid=%s  duration=%s  enforcements=%d  reason=%q\n",
			ban.BanID, emptyOr(ban.IP, "-"), emptyOr(ban.Name, "-"), emptyOr(ban.UID, "-"), dur, ban.Enforcements, ban.Reason)
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

func handleBanAddCommand(ctx context.Context, app *service.App, rest string) (string, error) {
	kind, rem := cutFirstArg(rest)
	val, tail := cutFirstArg(rem)
	if kind == "" || val == "" {
		return "", fmt.Errorf("usage: /banadd <ip|name|uid> <value> [durationSec] [reason]")
	}
	var dur int64
	reason := tail
	if tok, after := cutFirstArg(tail); tok != "" {
		if parsed, err := strconv.ParseInt(tok, 10, 64); err == nil && parsed >= 0 {
			dur = parsed
			reason = after
		}
	}
	req := service.AddBanReq{DurationSec: dur, Reason: reason}
	switch strings.ToLower(kind) {
	case "ip":
		req.IP = val
	case "name":
		req.Name = val
	case "uid":
		req.UID = val
	default:
		return "", fmt.Errorf("invalid ban target type %q (want ip|name|uid)", kind)
	}
	if _, err := app.Connection.AddBan(ctx, req); err != nil {
		return "", err
	}
	return fmt.Sprintf("Added ban (%s=%s, duration=%ds).", strings.ToLower(kind), val, dur), nil
}

func handleBanDelCommand(ctx context.Context, app *service.App, rest string) (string, error) {
	banID, err := strconv.ParseUint(strings.TrimSpace(rest), 10, 32)
	if err != nil || banID == 0 {
		return "", fmt.Errorf("usage: /bandel <banId>")
	}
	if _, err := app.Connection.DeleteBan(ctx, service.DeleteBanReq{BanID: uint32(banID)}); err != nil {
		return "", err
	}
	return fmt.Sprintf("Deleted ban #%d.", banID), nil
}
