//go:build windows

package main

import (
	"fmt"
	"strings"
)

// Colours follow the 2010 "NXE" Guide: charcoal panel, Xbox green highlight. All drawing is original; no Microsoft art.
const (
	cDim       = 0xA6000000
	cPanelTop  = 0xF2323232
	cPanelBot  = 0xF2171717
	cHeadTop   = 0xFFA4D14F
	cHeadBot   = 0xFF5E9A1E
	cSelTop    = 0xFFB5DD62
	cSelBot    = 0xFF6FA82B
	cWhite     = 0xFFFFFFFF
	cGrey      = 0xFFB4B4B4
	cDimText   = 0xFF7C7C7C
	cGreenText = 0xFF9BC848
	cOnline    = 0xFF63C13F
	cAway      = 0xFFF2B600
	cBusy      = 0xFFD9453B
	cOffline   = 0xFF5A5A5A
)

var tileColours = []uint32{0xFF2D6FB8, 0xFFC9302C, 0xFF8E44AD, 0xFFE67E22, 0xFF16A085, 0xFF7F8C8D, 0xFFD35400, 0xFF2C3E50}

func tileColour(tag string) uint32 {
	h := 0
	for _, r := range tag {
		h = h*31 + int(r)
	}
	if h < 0 {
		h = -h
	}
	return tileColours[h%len(tileColours)]
}

func statusColour(s Status) uint32 {
	switch s {
	case Online:
		return cOnline
	case Away:
		return cAway
	case Busy:
		return cBusy
	}
	return cOffline
}

func statusWord(s Status) string {
	return [...]string{"Online", "Away", "Busy", "Offline"}[s]
}

const (
	panelX, panelY, panelW, panelH = 70.0, 48.0, 520.0, 624.0
	headH                          = 96.0
	rowH, headRowH                 = 62.0, 30.0
	listTop, listBot               = panelY + headH + 8, panelY + panelH - 62
)

func drawGuide(c *canvas, g *Guide) {
	c.rect(0, 0, 1280, 720, cDim)
	c.round(panelX, panelY, panelW, panelH, 6, cPanelTop, cPanelBot)
	c.round(panelX, panelY, panelW, headH, 6, cHeadTop, cHeadBot)
	c.rect(panelX, panelY+headH-6, panelW, 6, cHeadBot)
	c.text(g.Title, panelX+24, panelY+10, panelW-48, 48, 28, true, cWhite, 0)
	c.text(g.Subtitle, panelX+24, panelY+54, panelW-48, 28, 14, false, 0xE6FFFFFF, 0)

	switch g.Screen {
	case ScreenFriends:
		drawFriends(c, g)
		drawLegend(c, [][2]string{{"A", "Select"}, {"B", "Back"}, {"Y", "Gamercard"}})
	case ScreenOptions:
		drawOptions(c, g)
		drawLegend(c, [][2]string{{"A", "Select"}, {"B", "Back"}})
	case ScreenText:
		drawText(c, g)
		drawLegend(c, [][2]string{{"A", "Done"}, {"B", "Cancel"}})
	case ScreenNotice:
		drawNotice(c, g)
		drawLegend(c, [][2]string{{"A", "OK"}})
	}
}

type row struct {
	header string
	idx    int // position in g.Order, -1 for a header
	y, h   float64
}

func friendRows(g *Guide) []row {
	var rows []row
	y := 0.0
	online, total := 0, len(g.Order)
	for _, i := range g.Order {
		if g.Friends[i].Status != Offline {
			online++
		}
	}
	for pos, i := range g.Order {
		if pos == 0 && online > 0 {
			rows = append(rows, row{header: fmt.Sprintf("ONLINE - %d", online), idx: -1, y: y, h: headRowH})
			y += headRowH
		}
		if pos == online && total > online {
			rows = append(rows, row{header: fmt.Sprintf("OFFLINE - %d", total-online), idx: -1, y: y, h: headRowH})
			y += headRowH
		}
		_ = i
		rows = append(rows, row{idx: pos, y: y, h: rowH})
		y += rowH
	}
	return rows
}

func drawFriends(c *canvas, g *Guide) {
	rows := friendRows(g)
	view := listBot - listTop
	for _, r := range rows {
		if r.idx == g.Cursor {
			if r.y < g.ScrollY {
				g.ScrollY = r.y
			}
			if r.y+r.h > g.ScrollY+view {
				g.ScrollY = r.y + r.h - view
			}
		}
	}
	for _, r := range rows {
		y := listTop + r.y - g.ScrollY
		if y < listTop-1 || y+r.h > listBot+1 {
			continue
		}
		if r.idx < 0 {
			c.text(r.header, panelX+28, y, 300, r.h, 12, true, cGreenText, 0)
			continue
		}
		f := g.Friends[g.Order[r.idx]]
		sel := r.idx == g.Cursor
		x, w := panelX+14, panelW-28
		if sel {
			c.round(x, y+2, w, r.h-4, 4, cSelTop, cSelBot)
		}
		tag, sub := uint32(cWhite), uint32(cGrey)
		if f.Status == Offline {
			tag, sub = cDimText, cDimText
		}
		if sel {
			tag, sub = cWhite, 0xE6FFFFFF
		}
		drawTile(c, x+10, y+9, 44, f.Tag, f.Status == Offline)
		c.text(f.Tag, x+66, y+6, w-120, 28, 18, true, tag, 0)
		c.text(f.Presence, x+66, y+31, w-120, 22, 13, false, sub, 0)
		c.ellipse(x+w-34, y+r.h/2-8, 16, 16, statusColour(f.Status))
		if f.Status == Offline {
			c.ellipse(x+w-31, y+r.h/2-5, 10, 10, 0xFF202020)
		}
		if f.Joinable {
			c.text("JOIN", x+w-92, y+6, 50, 20, 11, true, cWhite, 2)
		}
	}
}

func drawTile(c *canvas, x, y, size float64, tag string, dim bool) {
	col := tileColour(tag)
	if dim {
		col = 0xFF454545
	}
	c.round(x, y, size, size, 3, col, col-0x00282828)
	c.text(strings.ToUpper(tag[:1]), x, y, size, size, size*0.55, true, cWhite, 1)
}

func drawOptions(c *canvas, g *Guide) {
	f := g.Selected()
	x, y := panelX+14, listTop+4
	c.round(x, y, panelW-28, 92, 4, 0x33FFFFFF, 0x1AFFFFFF)
	drawTile(c, x+12, y+12, 68, f.Tag, false)
	c.text(f.Tag, x+96, y+12, panelW-140, 34, 24, true, cWhite, 0)
	line := statusWord(f.Status) + " - " + f.Presence
	if f.Presence == statusWord(f.Status) {
		line = f.Presence
	}
	c.text(line, x+96, y+50, panelW-140, 26, 14, false, cGrey, 0)
	oy := y + 108
	for i := 0; i < optCount; i++ {
		en := g.OptionEnabled(i)
		sel := i == g.Opt
		if sel {
			c.round(x, oy, panelW-28, 52, 4, cSelTop, cSelBot)
		}
		col := uint32(cWhite)
		if !en {
			col = cDimText
		}
		c.text(OptionLabels[i], x+20, oy, panelW-80, 52, 18, sel, col, 0)
		if i == OptMessage && g.Message != "" {
			c.text("added", x, oy, panelW-48, 52, 12, true, cGreenText, 2)
		}
		if i == OptVoice && g.Voice {
			c.text("0:07 / 0:15", x, oy, panelW-48, 52, 12, true, cGreenText, 2)
		}
		oy += 54
	}
	if g.Message != "" {
		by := oy + 10
		c.text("MESSAGE", x+4, by, 200, 20, 11, true, cGreenText, 0)
		c.round(x, by+24, panelW-28, 64, 8, 0x2EFFFFFF, 0x1AFFFFFF)
		c.paragraph(g.Message, x+14, by+32, panelW-56, 52, 15, cWhite, 0)
	}
}

func drawLegend(c *canvas, items [][2]string) {
	y := panelY + panelH - 48
	c.rect(panelX+14, y-8, panelW-28, 1, 0x33FFFFFF)
	x := panelX + 24
	for _, it := range items {
		col := map[string]uint32{"A": 0xFF4C9F2E, "B": 0xFFC9302C, "X": 0xFF2D6FB8, "Y": 0xFFE0A800}[it[0]]
		c.ellipse(x, y+4, 26, 26, col)
		c.text(it[0], x, y+4, 26, 26, 14, true, cWhite, 1)
		c.text(it[1], x+34, y+4, 110, 26, 15, false, cWhite, 0)
		x += 40 + float64(len(it[1]))*9 + 20
	}
}

func drawText(c *canvas, g *Guide) {
	f := g.Selected()
	x, y := panelX+14, listTop+4
	c.text("Message to "+f.Tag, x+10, y, panelW-48, 34, 20, true, cWhite, 0)
	c.text("They will see it with your invite.", x+10, y+34, panelW-48, 24, 13, false, cGrey, 0)
	c.round(x, y+72, panelW-28, 170, 6, 0xFF0E0E0E, 0xFF1E1E1E)
	text := g.Draft
	if text == "" {
		c.paragraph("Type your message", x+16, y+82, panelW-60, 28, 16, cDimText, 0)
	} else {
		c.paragraph(text, x+16, y+82, panelW-60, 150, 16, cWhite, 0)
	}
	c.text(fmt.Sprintf("%d / %d", len([]rune(g.Draft)), MaxMessage), x, y+246, panelW-28, 22, 12, false, cDimText, 2)
}

func drawNotice(c *canvas, g *Guide) {
	x, y := panelX+14, listTop+60
	col := uint32(cOnline)
	title := "Invite sent"
	if !g.NoticeOK {
		col, title = cBusy, "Could not send the invite"
	}
	c.ellipse(panelW/2+panelX-30, y, 60, 60, col)
	mark := "✓"
	if !g.NoticeOK {
		mark = "!"
	}
	c.text(mark, panelW/2+panelX-30, y, 60, 60, 34, true, cWhite, 1)
	c.text(title, x, y+84, panelW-28, 40, 24, true, cWhite, 1)
	c.round(x+20, y+138, panelW-68, 120, 8, 0x26FFFFFF, 0x14FFFFFF)
	c.paragraph(g.Notice, x+36, y+160, panelW-100, 96, 16, cGrey, 1)
}
