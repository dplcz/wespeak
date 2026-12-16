package book

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ts3client/protocol"
)

// ChannelNode represents a channel in the ordered server tree along with its visible clients and subchannels.
type ChannelNode struct {
	Channel   *Channel       `json:"channel"`
	Clients   []*Client      `json:"clients,omitempty"`
	Children  []*ChannelNode `json:"children,omitempty"`
	Depth     int            `json:"depth"`
	Encrypted bool           `json:"encrypted"` // Effective voice encryption status
}

// BuildChannelTree constructs a deep-copied, properly ordered channel tree from conn.
// Channels under each parent are ordered via their predecessor linked list (Order == 0 first,
// then Order == prev.Id, etc.), with deterministic fallback ordering for any broken links or cycles.
func BuildChannelTree(conn *Connection) []*ChannelNode {
	if conn == nil || len(conn.Channels) == 0 {
		return nil
	}

	byParent := make(map[protocol.ChannelId][]*Channel)
	for _, ch := range conn.Channels {
		parent := ch.Parent
		// Treat channels referencing a missing parent as root-level orphans so nothing disappears.
		if parent != 0 {
			if _, exists := conn.Channels[parent]; !exists {
				parent = 0
			}
		}
		byParent[parent] = append(byParent[parent], ch)
	}

	clientsByChannel := make(map[protocol.ChannelId][]*Client)
	for _, cl := range conn.Clients {
		clientsByChannel[cl.Channel] = append(clientsByChannel[cl.Channel], cl.Clone())
	}
	for cid := range clientsByChannel {
		slices.SortFunc(clientsByChannel[cid], compareClientsTS3)
	}

	visited := make(map[protocol.ChannelId]bool, len(conn.Channels))

	var buildLevel func(parent protocol.ChannelId, depth int) []*ChannelNode
	buildLevel = func(parent protocol.ChannelId, depth int) []*ChannelNode {
		siblings := orderSiblings(byParent[parent])
		if len(siblings) == 0 {
			return nil
		}
		nodes := make([]*ChannelNode, 0, len(siblings))
		for _, ch := range siblings {
			if visited[ch.Id] {
				continue
			}
			visited[ch.Id] = true
			chCopy := ch.Clone()
			node := &ChannelNode{
				Channel:   chCopy,
				Clients:   clientsByChannel[ch.Id],
				Depth:     depth,
				Encrypted: conn.Server.IsChannelVoiceEncrypted(chCopy),
			}
			node.Children = buildLevel(ch.Id, depth+1)
			nodes = append(nodes, node)
		}
		return nodes
	}

	roots := buildLevel(0, 0)

	// Guard against any parent cycle among non-root channels: append any unvisited channels deterministically.
	if len(visited) < len(conn.Channels) {
		var leftovers []*Channel
		for _, ch := range conn.Channels {
			if !visited[ch.Id] {
				leftovers = append(leftovers, ch)
			}
		}
		slices.SortFunc(leftovers, compareChannelsByID)
		for _, ch := range leftovers {
			if visited[ch.Id] {
				continue
			}
			visited[ch.Id] = true
			chCopy := ch.Clone()
			node := &ChannelNode{
				Channel:   chCopy,
				Clients:   clientsByChannel[ch.Id],
				Depth:     0,
				Encrypted: conn.Server.IsChannelVoiceEncrypted(chCopy),
			}
			node.Children = buildLevel(ch.Id, 1)
			roots = append(roots, node)
		}
	}

	return roots
}

// orderSiblings sorts sibling channels sharing a parent according to TS3's Order predecessor chain.
func orderSiblings(siblings []*Channel) []*Channel {
	if len(siblings) <= 1 {
		return siblings
	}

	// Deterministic tie-breaking by ChannelId when multiple channels reference the same predecessor.
	sorted := append([]*Channel(nil), siblings...)
	slices.SortFunc(sorted, compareChannelsByID)

	byPrev := make(map[protocol.ChannelId][]*Channel, len(sorted))
	inSet := make(map[protocol.ChannelId]bool, len(sorted))
	for _, ch := range sorted {
		inSet[ch.Id] = true
		byPrev[ch.Order] = append(byPrev[ch.Order], ch)
	}

	out := make([]*Channel, 0, len(sorted))
	placed := make(map[protocol.ChannelId]bool, len(sorted))

	var emitChain func(prev protocol.ChannelId)
	emitChain = func(prev protocol.ChannelId) {
		nexts := byPrev[prev]
		for _, ch := range nexts {
			if placed[ch.Id] {
				continue
			}
			placed[ch.Id] = true
			out = append(out, ch)
			emitChain(ch.Id)
		}
	}

	// Start from Order == 0 (head of sibling list).
	emitChain(0)

	// Fallback for broken predecessor links (Order references a channel outside this sibling set) or cycles.
	if len(out) < len(sorted) {
		for _, ch := range sorted {
			if placed[ch.Id] {
				continue
			}
			if ch.Order == 0 || !inSet[ch.Order] {
				placed[ch.Id] = true
				out = append(out, ch)
				emitChain(ch.Id)
			}
		}
	}
	if len(out) < len(sorted) {
		for _, ch := range sorted {
			if placed[ch.Id] {
				continue
			}
			placed[ch.Id] = true
			out = append(out, ch)
			emitChain(ch.Id)
		}
	}

	return out
}

func compareChannelsByID(a, b *Channel) int {
	return cmp.Compare(a.Id, b.Id)
}

// compareClientsTS3 sorts clients in official TeamSpeak 3 display order:
// TalkPower descending, then case-insensitive Nickname ascending, then exact Nickname, then ClientId ascending.
func compareClientsTS3(a, b *Client) int {
	if a.TalkPower != b.TalkPower {
		if a.TalkPower > b.TalkPower {
			return -1
		}
		return 1
	}
	if c := cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Name, b.Name); c != 0 {
		return c
	}
	return cmp.Compare(a.Id, b.Id)
}

// FormatChannelTree renders the ordered channel tree and online clients into a readable multi-line string.
func FormatChannelTree(roots []*ChannelNode, ownClientID protocol.ClientId) string {
	var b strings.Builder
	var walk func(nodes []*ChannelNode, prefix string)
	walk = func(nodes []*ChannelNode, prefix string) {
		for i, n := range nodes {
			last := i == len(nodes)-1
			branch := "|-- "
			childPrefix := prefix + "|   "
			if last {
				branch = "`-- "
				childPrefix = prefix + "    "
			}

			var tags []string
			if n.Channel.IsDefault != nil && *n.Channel.IsDefault {
				tags = append(tags, "default")
			}
			if n.Channel.HasPassword != nil && *n.Channel.HasPassword {
				tags = append(tags, "pw")
			}
			if n.Encrypted {
				tags = append(tags, "enc")
			}
			if n.Channel.Subscribed {
				tags = append(tags, "sub")
			}
			tagStr := ""
			if len(tags) > 0 {
				tagStr = " [" + strings.Join(tags, ",") + "]"
			}
			fmt.Fprintf(&b, "%s%s#%d %s%s\n", prefix, branch, n.Channel.Id, n.Channel.Name, tagStr)

			for _, cl := range n.Clients {
				marker := "-"
				if cl.Id == ownClientID {
					marker = "*"
				}
				var ctags []string
				if cl.IsWhispering {
					ctags = append(ctags, "WHISP")
				} else if cl.IsTalking {
					ctags = append(ctags, "TALK")
				}
				if cl.InputMuted {
					ctags = append(ctags, "M")
				}
				if cl.OutputMuted {
					ctags = append(ctags, "D")
				}
				if cl.AwayMessage != nil {
					if *cl.AwayMessage != "" {
						ctags = append(ctags, "Away:"+*cl.AwayMessage)
					} else {
						ctags = append(ctags, "Away")
					}
				}
				if cl.TalkPowerGranted {
					ctags = append(ctags, "TP")
				}
				if cl.IsPrioritySpeaker {
					ctags = append(ctags, "PS")
				}
				if cl.IsChannelCommander {
					ctags = append(ctags, "CC")
				}
				if cl.ClientType == protocol.ClientTypeQuery {
					ctags = append(ctags, "Query")
				}
				ctagStr := ""
				if len(ctags) > 0 {
					ctagStr = " (" + strings.Join(ctags, ", ") + ")"
				}
				fmt.Fprintf(&b, "%s%s [%d] %s%s\n", childPrefix, marker, cl.Id, cl.Name, ctagStr)
			}

			if len(n.Children) > 0 {
				walk(n.Children, childPrefix)
			}
		}
	}
	walk(roots, "")
	return b.String()
}
