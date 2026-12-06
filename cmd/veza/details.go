package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/gen2brain/iup-go/iup"
)

var detailsPopover iup.Ihandle

func elapsed(d time.Duration) string {
	d = d.Round(time.Second)

	switch {
	case d >= 24*time.Hour:
		return fmt.Sprintf("%d days %d h", d/(24*time.Hour), d%(24*time.Hour)/time.Hour)
	case d >= time.Hour:
		return fmt.Sprintf("%d h %d min", d/time.Hour, d%time.Hour/time.Minute)
	case d >= time.Minute:
		if d%time.Minute == 0 {
			return fmt.Sprintf("%d min", d/time.Minute)
		}

		return fmt.Sprintf("%d min %d s", d/time.Minute, d%time.Minute/time.Second)
	}

	return fmt.Sprintf("%d s", d/time.Second)
}

func facts(s *session) [][2]string {
	rows := [][2]string{{"Session", s.title}}

	if s.node != nil {
		rows = append(rows, [2]string{"Connection", strings.Join(s.node.Path(), " / ")})

		lines := strings.Split(nodeTip(s.node), "\n")
		if len(lines) > 1 {
			rows = append(rows, [2]string{"Address", lines[1]})
		}
	}

	if since := s.since.Load(); since > 0 {
		at := time.Unix(since, 0)
		rows = append(rows, [2]string{"Connected", fmt.Sprintf("%s, since %s", elapsed(time.Since(at)), at.Format("15:04:05"))})
	} else if s.node != nil {
		rows = append(rows, [2]string{"Connected", "no"})
	}

	if s.facts != nil {
		rows = append(rows, s.facts()...)
	}

	if s.cluster != "" {
		rows = append(rows, [2]string{"Cluster", s.cluster})
	}

	return rows
}

func showDetails(s *session) {
	if detailsPopover != 0 {
		iup.Destroy(detailsPopover)
		detailsPopover = 0
	}

	var cells []iup.Ihandle

	for _, row := range facts(s) {
		cells = append(cells,
			iup.Label(row[0]).SetAttributes(`FGCOLOR="128 128 128", ALIGNMENT=ALEFT:ATOP`),
			iup.Label(literal(row[1])).SetAttributes("ALIGNMENT=ALEFT:ATOP"),
		)
	}

	grid := iup.GridBox(cells...).SetAttributes("ORIENTATION=HORIZONTAL, NUMDIV=2, GAPLIN=6, GAPCOL=14, SIZECOL=-1, SIZELIN=-1")

	detailsPopover = iup.Popover(iup.Vbox(grid).SetAttributes("NMARGIN=14x12"))
	_, _, height := iup.GetInt2(s.focus, "RASTERSIZE")

	detailsPopover.SetAttributes("PLACEMENT=BOTTOMLEFT, AUTOHIDE=YES, ARROW=NO")
	detailsPopover.SetAttribute("OFFSETX", 12)
	detailsPopover.SetAttribute("OFFSETY", 12-height)
	iup.SetAttributeHandle(detailsPopover, "ANCHOR", s.focus)
	detailsPopover.SetAttribute("VISIBLE", "YES")
}
