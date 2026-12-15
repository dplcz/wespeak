package book

import (
	"strings"

	"ts3client/protocol"
)

// Custom mapping functions referenced by tsdeclarations/MessagesToBook.toml and invoked by sync_gen.go.
// Note: sync_gen.go invokes custom functions BEFORE copying explicit/implicit fields so functions such
// as fnChannelOrderCmFun can inspect pre-update state (e.g. dst.Parent before it changes to m.ParentId).

func (c *Connection) fnSetClientDataFun(dst *Server, m *protocol.InitServer) {
	c.OwnClient = m.ClientId
	if m.LicenseType != nil {
		dst.License = *m.LicenseType
	}
	// Reset entity maps on fresh InitServer so reconnects never retain stale objects.
	c.Clients = make(map[protocol.ClientId]*Client)
	c.Channels = make(map[protocol.ChannelId]*Channel)
	c.ServerGroups = make(map[protocol.ServerGroupId]*ServerGroup)
	c.ChannelGroups = make(map[protocol.ChannelGroupId]*ChannelGroup)
}

func (c *Connection) fnChannelTypeClFun(dst *Channel, m *protocol.ChannelList) {
	dst.ChannelType = channelTypeFromFlags(m.IsPermanent, m.IsSemiPermanent)
}

func (c *Connection) fnChannelTypeCcFun(dst *Channel, m *protocol.ChannelCreated) {
	perm := m.IsPermanent != nil && *m.IsPermanent
	semi := m.IsSemiPermanent != nil && *m.IsSemiPermanent
	dst.ChannelType = channelTypeFromFlags(perm, semi)
}

func (c *Connection) fnChannelTypeCeFun(dst *Channel, m *protocol.ChannelEdited) {
	if m.IsPermanent == nil && m.IsSemiPermanent == nil {
		return
	}
	perm := dst.ChannelType == protocol.ChannelTypePermanent
	semi := dst.ChannelType == protocol.ChannelTypeSemiPermanent
	if m.IsPermanent != nil {
		perm = *m.IsPermanent
		if perm {
			semi = false
		}
	}
	if m.IsSemiPermanent != nil {
		semi = *m.IsSemiPermanent
		if semi {
			perm = false
		}
	}
	dst.ChannelType = channelTypeFromFlags(perm, semi)
}

func channelTypeFromFlags(permanent, semiPermanent bool) protocol.ChannelType {
	if permanent {
		return protocol.ChannelTypePermanent
	}
	if semiPermanent {
		return protocol.ChannelTypeSemiPermanent
	}
	return protocol.ChannelTypeTemporary
}

func (c *Connection) fnChannelCodecCcFun(dst *Channel, m *protocol.ChannelCreated) {
	if m.Codec != nil {
		dst.Codec = *m.Codec
		return
	}
	dst.Codec = protocol.CodecOpusVoice
}

func (c *Connection) fnMaxClientsClFun(dst *Channel, m *protocol.ChannelList) {
	mc := maxClientsValue(m.MaxClients, m.IsMaxClientsUnlimited)
	dst.MaxClients = &mc
	mfc := maxFamilyClientsValue(m.MaxFamilyClients, m.IsMaxFamilyClientsUnlimited, m.InheritsMaxFamilyClients)
	dst.MaxFamilyClients = &mfc
}

func (c *Connection) fnMaxClientsCcFun(dst *Channel, m *protocol.ChannelCreated) {
	if m.MaxClients != nil || m.IsMaxClientsUnlimited != nil {
		raw := int32(-1)
		if m.MaxClients != nil {
			raw = *m.MaxClients
		}
		unlim := m.IsMaxClientsUnlimited != nil && *m.IsMaxClientsUnlimited
		if m.IsMaxClientsUnlimited == nil && raw < 0 {
			unlim = true
		}
		mc := maxClientsValue(raw, unlim)
		dst.MaxClients = &mc
	}
	if m.MaxFamilyClients != nil || m.IsMaxFamilyClientsUnlimited != nil || m.InheritsMaxFamilyClients != nil {
		raw := int32(-1)
		if m.MaxFamilyClients != nil {
			raw = *m.MaxFamilyClients
		}
		unlim := m.IsMaxFamilyClientsUnlimited != nil && *m.IsMaxFamilyClientsUnlimited
		inh := m.InheritsMaxFamilyClients != nil && *m.InheritsMaxFamilyClients
		if m.IsMaxFamilyClientsUnlimited == nil && m.InheritsMaxFamilyClients == nil && raw < 0 {
			unlim = true
		}
		mfc := maxFamilyClientsValue(raw, unlim, inh)
		dst.MaxFamilyClients = &mfc
	}
}

func (c *Connection) fnMaxClientsCeFun(dst *Channel, m *protocol.ChannelEdited) {
	if m.MaxClients != nil || m.IsMaxClientsUnlimited != nil {
		switch {
		case m.IsMaxClientsUnlimited != nil && *m.IsMaxClientsUnlimited:
			mc := UnlimitedClients()
			dst.MaxClients = &mc
		case m.MaxClients != nil:
			mc := maxClientsValue(*m.MaxClients, false)
			dst.MaxClients = &mc
		default:
			// IsMaxClientsUnlimited explicitly switched to false without a numeric field.
			var limit uint16
			if dst.MaxClients != nil {
				limit = dst.MaxClients.Limit
			}
			mc := LimitedClients(limit)
			dst.MaxClients = &mc
		}
	}

	if m.MaxFamilyClients != nil || m.IsMaxFamilyClientsUnlimited != nil || m.InheritsMaxFamilyClients != nil {
		switch {
		case m.InheritsMaxFamilyClients != nil && *m.InheritsMaxFamilyClients:
			mfc := InheritedClients()
			dst.MaxFamilyClients = &mfc
		case m.IsMaxFamilyClientsUnlimited != nil && *m.IsMaxFamilyClientsUnlimited:
			mfc := UnlimitedClients()
			dst.MaxFamilyClients = &mfc
		case m.MaxFamilyClients != nil:
			mfc := maxFamilyClientsValue(*m.MaxFamilyClients, false, false)
			dst.MaxFamilyClients = &mfc
		default:
			var limit uint16
			if dst.MaxFamilyClients != nil {
				limit = dst.MaxFamilyClients.Limit
			}
			mfc := LimitedClients(limit)
			dst.MaxFamilyClients = &mfc
		}
	}
}

func maxClientsValue(raw int32, unlimited bool) MaxClients {
	if unlimited || raw < 0 {
		return UnlimitedClients()
	}
	if raw > 0xFFFF {
		return LimitedClients(0xFFFF)
	}
	return LimitedClients(uint16(raw))
}

func maxFamilyClientsValue(raw int32, unlimited, inherited bool) MaxClients {
	if inherited {
		return InheritedClients()
	}
	if unlimited || raw < 0 {
		return UnlimitedClients()
	}
	if raw > 0xFFFF {
		return LimitedClients(0xFFFF)
	}
	return LimitedClients(uint16(raw))
}

// --- Channel predecessor linked-list (Order) maintenance ---

func (c *Connection) unlinkChannelOrder(id, parent, oldOrder protocol.ChannelId) {
	for _, ch := range c.Channels {
		if ch.Id != id && ch.Parent == parent && ch.Order == id {
			ch.Order = oldOrder
		}
	}
}

func (c *Connection) insertChannelOrder(id, parent, newOrder protocol.ChannelId) {
	for _, ch := range c.Channels {
		if ch.Id != id && ch.Parent == parent && ch.Order == newOrder {
			ch.Order = id
		}
	}
}

func (c *Connection) fnChannelOrderCcFun(dst *Channel, m *protocol.ChannelCreated) {
	if m.Order == dst.Id {
		dst.Order = 0
		return
	}
	c.insertChannelOrder(dst.Id, m.ParentId, m.Order)
	dst.Order = m.Order
}

func (c *Connection) fnChannelOrderCeFun(dst *Channel, m *protocol.ChannelEdited) {
	if m.Order == nil {
		return
	}
	newOrder := *m.Order
	if newOrder == dst.Order || newOrder == dst.Id {
		return
	}
	c.unlinkChannelOrder(dst.Id, dst.Parent, dst.Order)
	c.insertChannelOrder(dst.Id, dst.Parent, newOrder)
	dst.Order = newOrder
}

func (c *Connection) fnChannelOrderCmFun(dst *Channel, m *protocol.ChannelMoved) {
	oldParent := dst.Parent
	oldOrder := dst.Order
	newParent := m.ParentId
	newOrder := m.Order
	if newOrder == dst.Id {
		newOrder = 0
	}
	if newParent == oldParent && newOrder == oldOrder {
		return
	}
	c.unlinkChannelOrder(dst.Id, oldParent, oldOrder)
	c.insertChannelOrder(dst.Id, newParent, newOrder)
	dst.Order = newOrder
}

func (c *Connection) onChannelDeleted(old *Channel) {
	if old == nil {
		return
	}
	c.unlinkChannelOrder(old.Id, old.Parent, old.Order)
}

func (c *Connection) fnChannelSubscribeFun(dst *Channel, _ *protocol.ChannelSubscribed) {
	dst.Subscribed = true
}

func (c *Connection) fnChannelUnsubscribeFun(dst *Channel, _ *protocol.ChannelUnsubscribed) {
	dst.Subscribed = false
}

// --- Client mapping functions & lifecycle hooks ---

func (c *Connection) fnAwayCevFun(dst *Client, m *protocol.ClientEnterView) {
	if m.IsAway {
		msg := m.AwayMessage
		dst.AwayMessage = &msg
		return
	}
	dst.AwayMessage = nil
}

func (c *Connection) fnAwayCuFun(dst *Client, m *protocol.ClientUpdated) {
	if m.IsAway != nil {
		if !*m.IsAway {
			dst.AwayMessage = nil
			return
		}
		if m.AwayMessage != nil {
			msg := *m.AwayMessage
			dst.AwayMessage = &msg
		} else if dst.AwayMessage == nil {
			empty := ""
			dst.AwayMessage = &empty
		}
		return
	}
	if m.AwayMessage != nil {
		if dst.AwayMessage != nil || *m.AwayMessage != "" {
			msg := *m.AwayMessage
			dst.AwayMessage = &msg
		}
	}
}

func (c *Connection) fnClientTypeCevFun(dst *Client, m *protocol.ClientEnterView) {
	dst.ClientType = m.ClientType
}

func (c *Connection) fnTalkPowerCevFun(dst *Client, m *protocol.ClientEnterView) {
	if m.TalkPowerRequestTime == 0 {
		dst.TalkPowerRequest = nil
		return
	}
	dst.TalkPowerRequest = &TalkPowerRequest{
		Time:    m.TalkPowerRequestTime,
		Message: m.TalkPowerRequestMessage,
	}
}

func (c *Connection) fnTalkPowerCuFun(dst *Client, m *protocol.ClientUpdated) {
	if m.TalkPowerRequestTime != nil {
		if *m.TalkPowerRequestTime == 0 {
			dst.TalkPowerRequest = nil
			return
		}
		msg := ""
		if m.TalkPowerRequestMessage != nil {
			msg = *m.TalkPowerRequestMessage
		} else if dst.TalkPowerRequest != nil {
			msg = dst.TalkPowerRequest.Message
		}
		dst.TalkPowerRequest = &TalkPowerRequest{
			Time:    *m.TalkPowerRequestTime,
			Message: msg,
		}
		return
	}
	if m.TalkPowerRequestMessage != nil && dst.TalkPowerRequest != nil {
		dst.TalkPowerRequest.Message = *m.TalkPowerRequestMessage
	}
}

func (c *Connection) fnSubscribeChannelFun(_ *Client, m *protocol.ClientMoved) {
	// Per ts3protocol.md §4.8: when our own client enters a channel, the server considers it
	// subscribed without sending a separate notifychannelsubscribed notification.
	if m.ClientId == c.OwnClient {
		if ch, ok := c.Channels[m.TargetChannelId]; ok {
			ch.Subscribed = true
		}
	}
}

func (c *Connection) onClientEntered(cl *Client) {
	// Per ts3protocol.md §4.8: our initial channel on login is implicitly subscribed.
	if cl != nil && cl.Id == c.OwnClient {
		if ch, ok := c.Channels[cl.Channel]; ok {
			ch.Subscribed = true
		}
	}
}

func (c *Connection) onClientChannelGroupChanged(cl *Client, m *protocol.ClientChannelGroupChanged) {
	// Wire field `cgi` (ChannelGroupIndex in Messages.toml) identifies the channel from which the group is inherited.
	if cl != nil && m != nil {
		cl.InheritedChannelGroupFromChannel = protocol.ChannelId(m.ChannelGroupIndex)
	}
}

func (c *Connection) fnAddressFun(dst *ConnectionClientData, m *protocol.ClientConnectionInfo) {
	if m.Ip == nil || strings.TrimSpace(string(*m.Ip)) == "" {
		return
	}
	ip := strings.TrimSpace(string(*m.Ip))
	// Strip surrounding brackets on IPv6 literals such as "[::1]".
	if strings.HasPrefix(ip, "[") && strings.HasSuffix(ip, "]") {
		ip = ip[1 : len(ip)-1]
	}
	var port uint16
	if m.Port != nil {
		port = *m.Port
	}
	addr := SocketAddr{IP: ip, Port: port}
	dst.ClientAddress = &addr
}
