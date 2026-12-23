package main

import "github.com/egoist/mygo/ui"

type iconSet struct {
	chat          *ui.SVG
	calendar      *ui.SVG
	search        *ui.SVG
	grid          *ui.SVG
	activity      *ui.SVG
	settings      *ui.SVG
	chevronLeft   *ui.SVG
	chevronRight  *ui.SVG
	chevronDown   *ui.SVG
	refresh       *ui.SVG
	plus          *ui.SVG
	send          *ui.SVG
	stop          *ui.SVG
	paperclip     *ui.SVG
	command       *ui.SVG
	externalLink  *ui.SVG
	trash         *ui.SVG
	check         *ui.SVG
	alert         *ui.SVG
	close         *ui.SVG
	more          *ui.SVG
	server        *ui.SVG
	globe         *ui.SVG
	folder        *ui.SVG
	terminal      *ui.SVG
	sliders       *ui.SVG
	telegram      *ui.SVG
	messageCircle *ui.SVG
	monitor       *ui.SVG
	copy          *ui.SVG
	arrowDown     *ui.SVG
}

func lucideIcon(body string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round">` + body + `</svg>`))
}

var icons = iconSet{
	chat:          lucideIcon(`<path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z"/>`),
	calendar:      lucideIcon(`<rect width="18" height="18" x="3" y="4" rx="2" ry="2"/><path d="M16 2v4"/><path d="M8 2v4"/><path d="M3 10h18"/>`),
	search:        lucideIcon(`<circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/>`),
	grid:          lucideIcon(`<rect width="7" height="7" x="3" y="3" rx="1"/><rect width="7" height="7" x="14" y="3" rx="1"/><rect width="7" height="7" x="14" y="14" rx="1"/><rect width="7" height="7" x="3" y="14" rx="1"/>`),
	activity:      lucideIcon(`<path d="M22 12h-2.48a2 2 0 0 0-1.93 1.46l-2.35 8.36a.25.25 0 0 1-.48 0L9.24 2.18a.25.25 0 0 0-.48 0l-2.35 8.36A2 2 0 0 1 4.49 12H2"/>`),
	settings:      lucideIcon(`<path d="M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.25a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.25a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2z"/><circle cx="12" cy="12" r="3"/>`),
	chevronLeft:   lucideIcon(`<path d="m15 18-6-6 6-6"/>`),
	chevronRight:  lucideIcon(`<path d="m9 18 6-6-6-6"/>`),
	chevronDown:   lucideIcon(`<path d="m6 9 6 6 6-6"/>`),
	refresh:       lucideIcon(`<path d="M21 12a9 9 0 1 1-9-9c2.52 0 4.93 1 6.74 2.74L21 8"/><path d="M21 3v5h-5"/>`),
	plus:          lucideIcon(`<path d="M5 12h14"/><path d="M12 5v14"/>`),
	send:          lucideIcon(`<path d="M12 19V5"/><path d="m5 12 7-7 7 7"/>`),
	stop:          lucideIcon(`<rect width="12" height="12" x="6" y="6" rx="2" fill="currentColor" stroke="none"/>`),
	paperclip:     lucideIcon(`<path d="m21.44 11.05-9.19 9.19a6 6 0 0 1-8.49-8.49l8.57-8.57A4 4 0 1 1 18 8.84l-8.59 8.57a2 2 0 0 1-2.83-2.83l8.49-8.48"/>`),
	command:       lucideIcon(`<path d="M15 6v12a3 3 0 1 0 3-3H6a3 3 0 1 0 3 3V6a3 3 0 1 0-3 3h12a3 3 0 1 0-3-3"/>`),
	externalLink:  lucideIcon(`<path d="M15 3h6v6"/><path d="M10 14 21 3"/><path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6"/>`),
	trash:         lucideIcon(`<path d="M3 6h18"/><path d="M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6"/><path d="M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2"/><path d="M10 11v6"/><path d="M14 11v6"/>`),
	check:         lucideIcon(`<path d="M20 6 9 17l-5-5"/>`),
	alert:         lucideIcon(`<path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3Z"/><path d="M12 9v4"/><path d="M12 17h.01"/>`),
	close:         lucideIcon(`<path d="M18 6 6 18"/><path d="m6 6 12 12"/>`),
	more:          lucideIcon(`<circle cx="5" cy="12" r="1" fill="currentColor"/><circle cx="12" cy="12" r="1" fill="currentColor"/><circle cx="19" cy="12" r="1" fill="currentColor"/>`),
	server:        lucideIcon(`<rect width="20" height="8" x="2" y="2" rx="2" ry="2"/><rect width="20" height="8" x="2" y="14" rx="2" ry="2"/><path d="M6 6h.01"/><path d="M6 18h.01"/>`),
	globe:         lucideIcon(`<circle cx="12" cy="12" r="10"/><path d="M12 2a14.5 14.5 0 0 0 0 20 14.5 14.5 0 0 0 0-20"/><path d="M2 12h20"/>`),
	folder:        lucideIcon(`<path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z"/>`),
	terminal:      lucideIcon(`<path d="m4 17 6-6-6-6"/><path d="M12 19h8"/>`),
	sliders:       lucideIcon(`<path d="M21 4h-7"/><path d="M10 4H3"/><path d="M21 12h-9"/><path d="M8 12H3"/><path d="M21 20h-5"/><path d="M12 20H3"/><path d="M14 2v4"/><path d="M8 10v4"/><path d="M16 18v4"/>`),
	telegram:      lucideIcon(`<path d="M14.536 21.686a.5.5 0 0 0 .937-.024l6.5-19a.496.496 0 0 0-.635-.635l-19 6.5a.5.5 0 0 0-.024.937l7.93 3.18a2 2 0 0 1 1.112 1.11z"/><path d="m21.854 2.147-10.94 10.939"/>`),
	messageCircle: lucideIcon(`<path d="M2.992 16.342a2 2 0 0 1 .094 1.167l-1.065 3.29a1 1 0 0 0 1.236 1.168l3.413-.998a2 2 0 0 1 1.099.092 10 10 0 1 0-4.777-4.719"/>`),
	monitor:       lucideIcon(`<rect width="20" height="14" x="2" y="3" rx="2"/><path d="M8 21h8"/><path d="M12 17v4"/>`),
	copy:          lucideIcon(`<rect width="14" height="14" x="8" y="8" rx="2"/><path d="M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2"/>`),
	arrowDown:     lucideIcon(`<path d="M12 5v14"/><path d="m19 12-7 7-7-7"/>`),
}
