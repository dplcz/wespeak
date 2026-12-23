package client

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"ts3client/internal/command"
	"ts3client/protocol"
)

// ErrChannelPartiallyUpdated means the server acknowledged a mutation before
// one of its permission updates failed. Retrying channelcreate would duplicate it.
var ErrChannelPartiallyUpdated = errors.New("channel saved but permissions were not fully applied")

// adminCommand adds numeric properties present in TS3 notifications but missing
// from the generated C2S structs. Keep the generated encoder for all other fields.
type adminCommand struct {
	protocol.C2SMessage
	extra command.Row
}

func (m *adminCommand) add(key string, value int64) {
	m.extra = append(m.extra, command.Field{Key: key, Value: strconv.FormatInt(value, 10), HasValue: true})
}

func (m *adminCommand) Encode() *command.Command {
	cmd := m.C2SMessage.Encode()
	cmd.Rows[0] = append(cmd.Rows[0], m.extra...)
	return cmd
}

func (m *adminCommand) EncodeString() string { return m.Encode().String() }

func adminSeconds(seconds *uint32) *protocol.DurationSeconds {
	if seconds == nil {
		return nil
	}
	return protocol.Ptr(protocol.DurationSeconds(*seconds))
}

// ValidateAdvanced checks only supplied fields. The server checks privileges
// and any constraints involving properties omitted from a partial edit.
func (p ChannelParams) ValidateAdvanced() error {
	if n := p.MaxFamilyClients; n != nil && (*n < -2 || *n > 65535) {
		return errors.New("maxFamilyClients must be between -2 and 65535")
	}
	if p.IsDefault != nil && *p.IsDefault {
		if p.ChannelType != nil && !strings.EqualFold(strings.TrimSpace(*p.ChannelType), "permanent") {
			return errors.New("default channels must be permanent")
		}
		if p.Password != nil && *p.Password != "" {
			return errors.New("default channels cannot require a password")
		}
	}
	return nil
}

func (p ChannelParams) familyLimit() (limit *int32, unlimited, inherited *bool) {
	if p.MaxFamilyClients == nil {
		return nil, nil, nil
	}
	n := *p.MaxFamilyClients
	return protocol.Ptr(max(n, -1)), protocol.Ptr(n == -1), protocol.Ptr(n == -2)
}

func (p ChannelParams) channelCreateCommand(msg *protocol.ChannelCreate) *adminCommand {
	msg.MaxFamilyClients, msg.IsMaxFamilyClientsUnlimited, msg.InheritsMaxFamilyClients = p.familyLimit()
	msg.PhoneticName = p.PhoneticName
	msg.IsDefault = p.IsDefault
	msg.IsUnencrypted = p.IsUnencrypted
	msg.DeleteDelay = adminSeconds(p.DeleteDelaySec)
	cmd := &adminCommand{C2SMessage: msg}
	if p.NeededTalkPower != nil {
		cmd.add("channel_needed_talk_power", int64(*p.NeededTalkPower))
	}
	return cmd
}

func (c *Client) createChannelWithOptions(ctx context.Context, msg *protocol.ChannelCreate, p ChannelParams) error {
	cmd := p.channelCreateCommand(msg)
	if p.IconID == nil && p.NeededSubscribePower == nil {
		return c.SendMessageAndWait(ctx, cmd)
	}

	// A successful channelcreate response has no cid. Listen before sending and
	// only trust our own matching notifychannelcreated, never a name-only lookup.
	events, cancel := c.Subscribe(32)
	defer cancel()
	own := c.OwnClientID()
	var parent protocol.ChannelId
	if msg.ParentId != nil {
		parent = *msg.ParentId
	}
	if err := c.SendMessageAndWait(ctx, cmd); err != nil {
		return err
	}
	wait, cancelWait := context.WithTimeout(ctx, defaultNotifyFetchWait)
	defer cancelWait()
	for {
		select {
		case <-wait.Done():
			return fmt.Errorf("%w: %w", ErrChannelPartiallyUpdated, wait.Err())
		case ev, ok := <-events:
			if !ok {
				return fmt.Errorf("%w: %w", ErrChannelPartiallyUpdated, ErrNotConnected)
			}
			e, ok := ev.(ChannelAddedEvent)
			if !ok || e.FromInitialList || e.InvokerID == nil || *e.InvokerID != own || own == 0 ||
				e.Channel == nil || e.Channel.Id == 0 || e.Channel.Parent != parent || e.Channel.Name != msg.Name {
				continue
			}
			return c.setChannelPermissions(ctx, e.Channel.Id, p, true)
		}
	}
}

func (p ChannelParams) applyChannelEdit(msg *protocol.ChannelEdit) {
	msg.MaxFamilyClients, msg.IsMaxFamilyClientsUnlimited, msg.InheritsMaxFamilyClients = p.familyLimit()
	msg.PhoneticName = p.PhoneticName
	msg.IsDefault = p.IsDefault
	msg.IsUnencrypted = p.IsUnencrypted
	msg.DeleteDelay = adminSeconds(p.DeleteDelaySec)
	msg.NeededTalkPower = p.NeededTalkPower
}

func (c *Client) editChannelWithOptions(ctx context.Context, msg *protocol.ChannelEdit, p ChannelParams) error {
	p.applyChannelEdit(msg)
	base := p
	base.IconID, base.NeededSubscribePower, base.ParentID = nil, nil, nil
	changed := base != (ChannelParams{})
	if changed {
		if err := c.SendMessageAndWait(ctx, msg); err != nil {
			return err
		}
	} else if p.IconID == nil && p.NeededSubscribePower == nil {
		return errors.New("client: at least one channel property is required")
	}
	return c.setChannelPermissions(ctx, msg.ChannelId, p, changed)
}

// Icon IDs and subscribe power are permissions, not channeledit properties.
// TS3 permission values are signed even for icons with the high bit set.
func (c *Client) setChannelPermissions(ctx context.Context, cid protocol.ChannelId, p ChannelParams, changed bool) error {
	set := func(key protocol.PermissionName, value int32) error {
		err := ctx.Err()
		if err == nil {
			err = c.SendMessageAndWait(ctx, &protocol.ChannelAddPerm{ChannelId: cid, PermissionNameId: protocol.Ptr(string(key)), PermissionValue: value})
		}
		if err != nil && changed {
			return fmt.Errorf("%w: %s: %w", ErrChannelPartiallyUpdated, key, err)
		}
		return err
	}
	if p.IconID != nil {
		if err := set(protocol.PermIIconId, int32(*p.IconID)); err != nil {
			return err
		}
		changed = true
	}
	if p.NeededSubscribePower != nil {
		return set(protocol.PermIChannelNeededSubscribePower, *p.NeededSubscribePower)
	}
	return nil
}

// ValidateAdvanced validates only changed values, so unusual legacy settings
// never block an unrelated edit.
func (p ServerEditParams) ValidateAdvanced() error {
	if p.HostBannerMode != nil && !protocol.HostBannerMode(*p.HostBannerMode).Valid() {
		return errors.New("invalid host banner mode")
	}
	if p.CodecEncryptionMode != nil && !p.CodecEncryptionMode.Valid() {
		return errors.New("invalid voice encryption mode")
	}
	if p.NeededIdentitySecurityLevel != nil && *p.NeededIdentitySecurityLevel > 64 {
		return errors.New("security level must be between 0 and 64")
	}
	for _, id := range []*uint64{p.DefaultServerGroupID, p.DefaultChannelGroupID, p.DefaultChannelAdminGroupID} {
		if id != nil && *id == 0 {
			return errors.New("default group IDs must be positive")
		}
	}
	for _, raw := range []*string{p.HostBannerURL, p.HostBannerGfxURL, p.HostButtonURL, p.HostButtonGfxURL} {
		if raw == nil || *raw == "" {
			continue
		}
		u, err := url.Parse(*raw)
		if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
			return errors.New("expected a valid HTTP(S) banner or button URL without credentials")
		}
	}
	return nil
}

func (p ServerEditParams) serverEditCommand(msg *protocol.ServerEdit) *adminCommand {
	msg.HostbannerUrl = p.HostBannerURL
	msg.HostbannerGfxUrl = p.HostBannerGfxURL
	msg.HostbannerGfxInterval = adminSeconds(p.HostBannerGfxIntervalSec)
	if p.HostBannerMode != nil {
		msg.HostbannerMode = protocol.Ptr(protocol.HostBannerMode(*p.HostBannerMode))
	}
	msg.HostbuttonTooltip = p.HostButtonTooltip
	msg.HostbuttonUrl = p.HostButtonURL
	msg.HostbuttonGfxUrl = p.HostButtonGfxURL
	msg.Icon = (*protocol.IconId)(p.IconID)
	msg.CodecEncryptionMode = p.CodecEncryptionMode
	msg.DefaultServerGroup = (*protocol.ServerGroupId)(p.DefaultServerGroupID)
	msg.DefaultChannelGroup = (*protocol.ChannelGroupId)(p.DefaultChannelGroupID)
	msg.DefaultChannelAdminGroup = (*protocol.ChannelGroupId)(p.DefaultChannelAdminGroupID)
	msg.AntifloodPointsTickReduce = p.AntifloodPointsTickReduce
	msg.AntifloodPointsToCommandBlock = p.AntifloodPointsToCommandBlock
	msg.AntifloodPointsToIpBlock = p.AntifloodPointsToIPBlock
	msg.ComplainAutobanCount = p.ComplainAutobanCount
	msg.ComplainAutobanTime = adminSeconds(p.ComplainAutobanTimeSec)
	msg.ComplainRemoveTime = adminSeconds(p.ComplainRemoveTimeSec)
	cmd := &adminCommand{C2SMessage: msg}
	for _, field := range []struct {
		key   string
		value *uint32
	}{
		{"virtualserver_min_client_version", p.MinClientVersion},
		{"virtualserver_min_android_version", p.MinAndroidVersion},
		{"virtualserver_min_ios_version", p.MinIOSVersion},
		{"virtualserver_antiflood_points_needed_plugin_block", p.AntifloodPointsToPluginBlock},
	} {
		if field.value != nil {
			cmd.add(field.key, int64(*field.value))
		}
	}
	return cmd
}
