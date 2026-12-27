package theme

import "github.com/egoist/mygo/ui"

func strokeIcon(shapes string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round">` + shapes + `</svg>`))
}

func filledIcon(shapes string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor" stroke="currentColor" stroke-width="1.2" stroke-linejoin="round">` + shapes + `</svg>`))
}

// Embedded crisp vector icon set for Calm Studio UI.
var (
	// Brand mark (geometric voice wave emblem)
	IconBrand = strokeIcon(`<path d="M12 3v18"/><path d="M8 7v10"/><path d="M16 7v10"/><path d="M4 10v4"/><path d="M20 10v4"/>`)

	// Navigation rail
	IconVoice    = strokeIcon(`<path d="M3 14h3a2 2 0 0 1 2 2v3a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-7a9 9 0 0 1 18 0v7a2 2 0 0 1-2 2h-1a2 2 0 0 1-2-2v-3a2 2 0 0 1 2-2h3"/>`)
	IconBookmark = strokeIcon(`<path d="m19 21-7-4-7 4V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2v16z"/>`)
	IconIdentity = strokeIcon(`<rect x="3" y="5" width="18" height="14" rx="2"/><circle cx="9" cy="11" r="2"/><path d="M6.5 16a3.5 3.5 0 0 1 5 0"/><path d="M14 10h4"/><path d="M14 14h3"/>`)
	IconSliders  = strokeIcon(`<path d="M4 7h8M16 7h4M4 17h4M12 17h8"/><circle cx="14" cy="7" r="2"/><circle cx="10" cy="17" r="2"/>`)
	IconSettings = strokeIcon(`<circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.7 1.7 0 0 0 .3 1.8l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-1.8-.3 1.7 1.7 0 0 0-1 1.5V21a2 2 0 1 1-4 0v-.1a1.7 1.7 0 0 0-1-1.5 1.7 1.7 0 0 0-1.8.3l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.7 1.7 0 0 0 .3-1.8 1.7 1.7 0 0 0-1.5-1H3a2 2 0 1 1 0-4h.1a1.7 1.7 0 0 0 1.5-1 1.7 1.7 0 0 0-.3-1.8l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.7 1.7 0 0 0 1.8.3H9a1.7 1.7 0 0 0 1-1.5V3a2 2 0 1 1 4 0v.1a1.7 1.7 0 0 0 1 1.5 1.7 1.7 0 0 0 1.8-.3l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0-.3 1.8V9c0 .7.4 1.3 1.1 1.5H21a2 2 0 1 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1z"/>`)

	IconCommander = strokeIcon(`<path d="M5 21V4l6-2 5 3 4-1v11l-4 1-5-3-6 2"/>`)
	IconRecording = strokeIcon(`<circle cx="12" cy="12" r="10"/><circle cx="12" cy="12" r="5" fill="currentColor"/>`)

	// Voice controls
	IconMic       = strokeIcon(`<rect x="9" y="3" width="6" height="11" rx="3"/><path d="M5 11a7 7 0 0 0 14 0"/><path d="M12 18v3"/><path d="M8 21h8"/>`)
	IconMicOff    = strokeIcon(`<line x1="2" y1="2" x2="22" y2="22"/><path d="M18.89 13.23A7.12 7.12 0 0 0 19 12v-1"/><path d="M5 11v1a7 7 0 0 0 12 4.9"/><path d="M15 9.34V6a3 3 0 0 0-5.68-1.33"/><path d="M9 9v3a3 3 0 0 0 5.12 2.12"/><path d="M12 19v2"/>`)
	IconHeadphone = strokeIcon(`<path d="M3 14h3a2 2 0 0 1 2 2v3a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-7a9 9 0 0 1 18 0v7a2 2 0 0 1-2 2h-1a2 2 0 0 1-2-2v-3a2 2 0 0 1 2-2h3"/>`)
	IconDeafen    = strokeIcon(`<line x1="2" y1="2" x2="22" y2="22"/><path d="M21 15v-3a9 9 0 0 0-13.9-7.5"/><path d="M3.5 9.4A9 9 0 0 0 3 12v7a2 2 0 0 0 2 2h1a2 2 0 0 0 2-2v-3a2 2 0 0 0-2-2H3"/><path d="M19 21a2 2 0 0 0 2-2v-1"/>`)
	IconAway      = strokeIcon(`<path d="M21 12.8A9 9 0 1 1 11.2 3 7 7 0 0 0 21 12.8z"/>`)
	IconWhisper   = strokeIcon(`<path d="M11 5 6 9H2v6h4l5 4V5z"/><path d="M15.5 8.5a5 5 0 0 1 0 7"/><path d="M19 6a8.5 8.5 0 0 1 0 12"/>`)
	IconVolume    = strokeIcon(`<path d="M11 5 6 9H2v6h4l5 4V5z"/><path d="M15.5 9.5a3.5 3.5 0 0 1 0 5"/>`)

	// Channel & server semantics
	IconServer     = strokeIcon(`<rect x="3" y="4" width="18" height="6" rx="2"/><rect x="3" y="14" width="18" height="6" rx="2"/><circle cx="7" cy="7" r=".8"/><circle cx="7" cy="17" r=".8"/>`)
	IconChannel    = strokeIcon(`<path d="M4 9h16M4 15h16M10 3 8 21M16 3l-2 18"/>`)
	IconShield     = strokeIcon(`<path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z"/><path d="m9 12 2 2 4-4"/>`)
	IconLock       = strokeIcon(`<rect x="5" y="11" width="14" height="10" rx="2"/><path d="M8 11V7a4 4 0 0 1 8 0v4"/>`)
	IconKey        = strokeIcon(`<circle cx="8" cy="15" r="4"/><path d="M10.8 12.2 20 3M16 7l3 3M18 5l2 2"/>`)
	IconMusic      = strokeIcon(`<path d="M9 18V5l12-2v13"/><circle cx="6" cy="18" r="3"/><circle cx="18" cy="16" r="3"/>`)
	IconHand       = strokeIcon(`<path d="M18 11V6a2 2 0 0 0-4 0v4"/><path d="M14 10V4a2 2 0 0 0-4 0v6"/><path d="M10 10V5a2 2 0 0 0-4 0v9"/><path d="M18 11a2 2 0 1 1 4 0v3a8 8 0 0 1-8 8h-2a8 8 0 0 1-7-4l-1.5-2.6a2 2 0 0 1 3-2.5L6 14"/>`)
	IconCheck      = strokeIcon(`<path d="M20 6 9 17l-5-5"/>`)
	IconStar       = strokeIcon(`<path d="m12 3 2.8 5.6 6.2.9-4.5 4.4 1.1 6.1L12 17.1 6.4 20l1.1-6.1L3 9.5l6.2-.9z"/>`)
	IconStarFilled = filledIcon(`<path d="m12 3 2.8 5.6 6.2.9-4.5 4.4 1.1 6.1L12 17.1 6.4 20l1.1-6.1L3 9.5l6.2-.9z"/>`)
	IconEye        = strokeIcon(`<path d="M2 12s3.5-6 10-6 10 6 10 6-3.5 6-10 6-10-6-10-6z"/><circle cx="12" cy="12" r="2.5"/>`)

	// Common actions
	IconSearch       = strokeIcon(`<circle cx="11" cy="11" r="7"/><path d="m21 21-4.3-4.3"/>`)
	IconPlus         = strokeIcon(`<path d="M12 5v14M5 12h14"/>`)
	IconClose        = strokeIcon(`<path d="M18 6 6 18M6 6l12 12"/>`)
	IconDisconnect   = strokeIcon(`<path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4"/><path d="m16 17 5-5-5-5"/><path d="M21 12H9"/>`)
	IconSend         = strokeIcon(`<path d="m22 2-7 20-4-9-9-4z"/><path d="M22 2 11 13"/>`)
	IconPoke         = strokeIcon(`<path d="M13 2 3 14h9l-1 8 10-12h-9z"/>`)
	IconChat         = strokeIcon(`<path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z"/>`)
	IconUsers        = strokeIcon(`<path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M22 21v-2a4 4 0 0 0-3-3.87"/><path d="M16 3.13a4 4 0 0 1 0 7.75"/>`)
	IconPanel        = strokeIcon(`<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M15 4v16"/>`)
	IconSignal       = strokeIcon(`<path d="M4 18v-3M9 18v-6M14 18V9M19 18V6"/>`)
	IconRefresh      = strokeIcon(`<path d="M21 12a9 9 0 1 1-2.64-6.36"/><path d="M21 3v6h-6"/>`)
	IconCopy         = strokeIcon(`<rect x="9" y="9" width="12" height="12" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/>`)
	IconImport       = strokeIcon(`<path d="M12 3v12"/><path d="m7 10 5 5 5-5"/><path d="M5 20h14"/>`)
	IconExport       = strokeIcon(`<path d="M12 15V3"/><path d="m7 8 5-5 5 5"/><path d="M5 20h14"/>`)
	IconFolder       = strokeIcon(`<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>`)
	IconEdit         = strokeIcon(`<path d="M12 20h9"/><path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4z"/>`)
	IconTrash        = strokeIcon(`<path d="M3 6h18"/><path d="M8 6V4h8v2"/><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6"/>`)
	IconChevronD     = strokeIcon(`<path d="m6 9 6 6 6-6"/>`)
	IconChevronU     = strokeIcon(`<path d="m18 15-6-6-6 6"/>`)
	IconChevronL     = strokeIcon(`<path d="m15 18-6-6 6-6"/>`)
	IconChevronR     = strokeIcon(`<path d="m9 18 6-6-6-6"/>`)
	IconActivity     = strokeIcon(`<path d="M4 12h4l2.5-6 4 12 2.5-6h3"/>`)
	IconImage        = strokeIcon(`<rect x="3" y="3" width="18" height="18" rx="2"/><circle cx="8.5" cy="8.5" r="1.5"/><path d="m21 15-5-5L5 21"/>`)
	IconExternalLink = strokeIcon(`<path d="M15 3h6v6"/><path d="M10 14 21 3"/><path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6"/>`)
)
