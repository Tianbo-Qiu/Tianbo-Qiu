package main

import (
	_ "embed"
	"encoding/base64"
	"fmt"
	"html"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/Tianbo-Qiu/Tianbo-Qiu/collector/activity"
)

// The big figures use Barlow Condensed SemiBold (SIL OFL, fonts/OFL.txt),
// subset to Latin-1 punctuation and digits and inlined so every viewer sees
// the same face; GitHub serves the SVG as an image, which can't load fonts.
//
//go:embed fonts/barlow-condensed-semibold.woff2
var condensedFont []byte

//go:embed dog.svg
var dogSVG string

// One light card: it reads as a printed sheet on GitHub's light and dark
// themes alike, so there is no dark variant.
const (
	width  = 840
	height = 735
	left   = 40
	right  = 800

	paper = "#FAF8F3"
	ink   = "#121212"
	hair  = "#D9D4CA"
	red   = "#D7263D"

	blue = "#2457B3"
)

// Advance widths in em of the condensed glyphs the big figures use. Digits
// have a fixed width, which lets long numbers scale to fit their column.
const digitAdvance = 0.475

var glyphAdvance = map[rune]float64{'+': 0.439, '−': 0.439, ',': 0.199, '.': 0.211, '%': 0.772}

func advance(r rune) float64 {
	if r >= '0' && r <= '9' {
		return digitAdvance
	}
	if a, ok := glyphAdvance[r]; ok {
		return a
	}
	return 0.5
}

func textWidth(s string, size float64) float64 {
	w := 0.0
	for _, r := range s {
		w += advance(r)
	}
	return w * size
}

// fit shrinks size so that width(size) fits in max.
func fit(size, max float64, width func(float64) float64) float64 {
	if w := width(size); w > max {
		return size * max / w
	}
	return size
}

func render(r *Report) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	rule := func(x, y, wd, h int, fill string) {
		w(`<rect x="%d" y="%d" width="%d" height="%d" fill="%s"/>`, x, y, wd, h, fill)
	}

	// Masthead. Keep the figures visible in static GitHub previews.
	w(`<g transform="translate(%d 19.5) scale(.315)">%s</g>`, left, dogSVG)
	w(`<text x="94" y="42" class="c head">THE DAILY CODE REPORT</text>`)
	w(`<text x="420" y="39" class="h mid">NO. %03d</text>`, r.Now.YearDay())
	w(`<text x="%d" y="39" class="h end">%s PT</text>`, right, strings.ToUpper(r.Now.Format("Mon 2 Jan 2006 · 15:04")))
	rule(left, 60, right-left, 2, ink)

	// One day's Git edits and the current tree are different measurements.
	label := "TODAY"
	if !r.ShownToday {
		if d, err := time.Parse(time.DateOnly, r.Shown.Date); err == nil {
			label = "LAST ACTIVE · " + strings.ToUpper(d.Format("Mon 2 Jan"))
		}
	}
	w(`<text x="40" y="89" class="h">%s</text>`, label)
	w(`<text x="440" y="89" class="h">TRACKED LINES · NONBLANK</text>`)
	rule(420, 78, 1, 153, hair)
	add, del := "+"+comma(r.Shown.Add), "−"+comma(r.Shown.Del)
	loc := comma(r.LOC)
	size := fit(106, 360, func(s float64) float64 { return textWidth(add, s) + 14 + textWidth(del, s*.55) })
	w(`<text x="40" y="177" class="c" font-size="%.1f">%s</text>`, size, add)
	w(`<text x="%.1f" y="177" class="c" font-size="%.1f" style="fill:%s">%s</text>`, 54+textWidth(add, size), size*.55, red, del)
	w(`<text x="440" y="177" class="c" font-size="%.1f">%s</text>`, fit(106, 360, func(s float64) float64 { return textWidth(loc, s) }), loc)
	w(`<text x="40" y="205" class="m">LINES · %s · %s</text>`, plural(r.Shown.Commits, "COMMIT"), plural(r.Shown.Files, "FILE"))
	if r.Shown.TopAdd > 0 {
		w(`<text x="40" y="225" class="m dim">%s OF ADDITIONS IN %s</text>`, esc(percent(float64(r.Shown.TopAdd)/float64(r.Shown.Add))), esc(shortLabel(strings.ToUpper(r.Shown.TopLang), 27)))
	}
	w(`<text x="440" y="205" class="m">%s · %s</text>`, plural(r.Repos, "REPO"), plural(r.Commits, "COMMIT"))
	w(`<text x="440" y="225" class="m dim">%s</text>`, esc(deltaText(r)))
	rule(left, 246, right-left, 1, ink)
	renderHistory(&b, r.Days)
	rule(left, 375, right-left, 1, ink)

	// Each column uses the same denominator as the file type table.
	for i, label := range [...]string{"SOURCE", "TESTS", "DOCS", "CONFIG & INFRA"} {
		x := left + i*200
		n := r.Purposes[i]
		if i > 0 {
			rule(x-20, 392, 1, 47, hair)
		}
		w(`<text x="%d" y="403" class="h">%s</text>`, x, esc(label))
		value := comma(n)
		size := fit(34, 104, func(size float64) float64 { return textWidth(value, size) })
		w(`<text x="%d" y="437" class="c" font-size="%.1f">%s</text>`, x, size, value)
		if r.LOC > 0 {
			w(`<text x="%d" y="436" class="m end dim">%s</text>`, x+160, esc(shareLabel(float64(n)/float64(r.LOC))))
		}
	}
	rule(left, 455, right-left, 1, ink)

	// Languages by line count.
	w(`<g transform="translate(0 80)">`)
	w(`<text x="%d" y="403" class="h">FILE TYPES · LINES</text>`, left)
	for i, l := range r.Langs {
		y := 435 + 44*i
		name := esc(shortLabel(l.Name, 21))
		if len(l.Others) > 0 {
			name += fmt.Sprintf(` <tspan class="m small dim">%d TYPES</tspan>`, len(l.Others))
		}
		w(`<text x="%d" y="%d" class="c name">%s</text>`, left, y, name)
		w(`<text x="300" y="%d" class="m end">%s</text>`, y, comma(l.Lines))
		w(`<text x="400" y="%d" class="c pct end">%s</text>`, y+2, esc(shareLabel(l.Frac)))
		rule(left, y+10, 360, 3, hair)
		w(`<rect x="%d" y="%d" width="%.1f" height="3" fill="%s" class="fill" style="animation-delay:%.1fs"/>`,
			left, y+10, math.Max(2, 360*l.Frac), ink, 0.1*float64(i))
	}
	rule(420, 391, 1, 200, hair)

	b.WriteString(renderActivity(r.Activity))

	// Footer.
	rule(left, 607, right-left, 1, ink)
	b.WriteString(aiMarks(left, 631))
	w(`<text x="%d" y="636" class="h end">GITHUB.COM/%s</text>`, right, esc(strings.ToUpper(r.Owner)))

	w(`</g>`)

	title := fmt.Sprintf("Daily code report for %s, %s lines added and %s removed, %s nonblank lines tracked", r.Shown.Date, comma(r.Shown.Add), comma(r.Shown.Del), loc)
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" role="img" aria-labelledby="title">
<title id="title">%s</title>
<style>%s</style>
<rect width="%d" height="%d" fill="%s"/>
%s
</svg>
`, width, height, width, height, esc(title), stylesheet(), width, height, paper, b.String())
}

// renderHistory shows additions and deletions on the same linear scale.
// The short baseline ticks mark days with no counted edits.
func renderHistory(b *strings.Builder, days []DayStat) {
	if len(days) == 0 {
		return
	}
	w := func(format string, args ...any) { fmt.Fprintf(b, format, args...) }
	var added, deleted, commits, active int
	peak := 1
	for _, d := range days {
		added += d.Add
		deleted += d.Del
		commits += d.Commits
		if d.Commits > 0 {
			active++
		}
		peak = max(peak, d.Add+d.Del)
	}
	w(`<text x="40" y="275" class="h">LAST %d DAYS</text>`, len(days))
	a, d := "+"+comma(added), "−"+comma(deleted)
	size := fit(34, 235, func(s float64) float64 { return textWidth(a, s) + 12 + textWidth(d, s) })
	w(`<text x="40" y="315" class="c" font-size="%.1f">%s<tspan dx="12" fill="%s">%s</tspan></text>`, size, a, red, d)
	w(`<text x="40" y="347" class="m">%s · %s</text>`, plural(commits, "COMMIT"), plural(active, "ACTIVE DAY"))

	const start = 300
	step := float64(right-start) / float64(len(days))
	const y = 335.0
	for _, guide := range []int{263, 299, 335} {
		w(`<path d="M300 %dH800" stroke="%s" stroke-dasharray="2 4"/>`, guide, hair)
	}
	for i, day := range days {
		x := start + float64(i)*step

		if day.Add+day.Del == 0 {
			w(`<rect x="%.2f" y="334" width="%.2f" height="1" fill="%s"/>`, x+2, step-4, hair)
		} else {
			// Give small edits a visible baseline while preserving their split.
			height := math.Max(2, 72*float64(day.Add+day.Del)/float64(peak))
			cut := height * float64(day.Del) / float64(day.Add+day.Del)
			w(`<g class="grow" style="animation-delay:%.2fs"><title>%s · +%s −%s</title>`, float64(i)*.012, esc(day.Date), comma(day.Add), comma(day.Del))
			w(`<rect x="%.2f" y="%.2f" width="%.2f" height="%.2f" fill="%s"/>`, x+2, y-height, step-4, height, ink)
			if day.Del > 0 {
				w(`<rect x="%.2f" y="%.2f" width="%.2f" height="%.2f" fill="%s"/>`, x+2, y-height, step-4, cut, red)
			}
			w(`</g>`)
		}
		if i == 0 || i == len(days)-1 || i == len(days)/2 {
			t, _ := time.Parse(time.DateOnly, day.Date)
			at, anchor := x+step/2, "mid"
			if i == 0 {
				at, anchor = start, ""
			} else if i == len(days)-1 {
				at, anchor = right, "end"
			}
			w(`<text x="%.1f" y="355" class="m dim %s">%s</text>`, at, anchor, strings.ToUpper(t.Format("2 Jan")))
		}
	}
}

func stylesheet() string {
	var s strings.Builder
	fmt.Fprintf(&s, `@font-face{font-family:'Report Condensed';font-weight:600;src:url(data:font/woff2;base64,%s) format('woff2')}`,
		base64.StdEncoding.EncodeToString(condensedFont))
	s.WriteString(`#masthead-dog{color:` + ink + `}`)
	s.WriteString(`text{fill:` + ink + `}`)
	s.WriteString(`.c{font-family:'Report Condensed','Barlow Condensed','Arial Narrow',sans-serif;font-weight:600;font-variant-numeric:tabular-nums}`)
	s.WriteString(`.h,.m{font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace}`)
	s.WriteString(`.h{font-size:11px;letter-spacing:1.6px;fill:#625D55}`)
	s.WriteString(`.m{font-size:12px;letter-spacing:.4px}`)
	s.WriteString(`.small{font-size:10px}`)
	s.WriteString(`.dim{fill:#6A655C}`)
	s.WriteString(`.head{font-size:21px;letter-spacing:2.5px}`)
	s.WriteString(`.name{font-size:18px}.name.small{font-size:16px}`)
	s.WriteString(`.pct{font-size:26px}`)
	s.WriteString(`.mid{text-anchor:middle}.end{text-anchor:end}`)
	s.WriteString(`.grow{transform-box:fill-box;transform-origin:50% 100%;animation:grow 1.2s cubic-bezier(.2,.8,.2,1) both}`)
	s.WriteString(`.fill{transform-box:fill-box;transform-origin:0 50%;animation:fill 1.4s cubic-bezier(.2,.8,.2,1) both}`)
	s.WriteString(`@keyframes grow{from{transform:scaleY(0)}to{transform:scaleY(1)}}`)
	s.WriteString(`@keyframes fill{from{transform:scaleX(0)}to{transform:scaleX(1)}}`)
	// Without motion every animation jumps to its end state.
	s.WriteString(`@media (prefers-reduced-motion:reduce){*{animation-duration:1ms!important;animation-delay:0s!important;animation-iteration-count:1!important}}`)
	return s.String()
}

// aiMarks draws the row of AI brand marks in ink, vertically centered on cy.
func aiMarks(x, cy int) string {
	const size, gap = 16, 14
	var b strings.Builder
	for _, l := range aiLogos {
		fmt.Fprintf(&b, `<svg x="%d" y="%d" width="%d" height="%d" viewBox="0 0 24 24"><path d="%s" fill="%s" fill-rule="evenodd"/></svg>`,
			x, cy-size/2, size, size, l.path, ink)
		x += size + gap
	}
	return b.String()
}

func deltaText(r *Report) string {
	switch {
	case r.LOCDelta > 0:
		return "↑ " + comma(r.LOCDelta) + " TODAY"
	case r.LOCDelta < 0:
		return "↓ " + comma(-r.LOCDelta) + " TODAY"
	default:
		return "NO CHANGE TODAY"
	}
}

// Keep long Linguist labels clear of the adjacent figures.
func shortLabel(name string, limit int) string {
	letters := []rune(name)
	if len(letters) <= limit {
		return name
	}
	return string(letters[:limit-1]) + "…"
}

func shareLabel(f float64) string {
	switch {
	case f > 0 && f < 0.001:
		return "<0.1%"
	case f < 1 && f > 0.999:
		return ">99.9%"
	default:
		return fmt.Sprintf("%.1f%%", 100*f)
	}
}

func percent(f float64) string {
	if f > 0 && f < 0.005 {
		return "<1%"
	}
	return strconv.Itoa(int(math.Round(f*100))) + "%"
}

func comma(n int) string { return comma64(int64(n)) }

func comma64(n int64) string {
	if n < 0 {
		return "-" + comma64(-n)
	}
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return comma(n) + " " + word + "S"
}

func esc(s string) string { return html.EscapeString(s) }

// renderActivity keeps tokens and work counts in separate units.
func renderActivity(a activity.Counts) string {
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }
	start, _ := time.Parse(time.DateOnly, activity.Start)
	w(`<g id="agent-activity"><text x="440" y="403" class="h">AGENT ACTIVITY · SINCE %s</text>`, strings.ToUpper(start.Format("2 Jan 2006")))
	if a == (activity.Counts{}) {
		w(`<text x="440" y="435" class="m dim">No activity recorded yet</text></g>`)
		return b.String()
	}
	generated := a.Generated()
	for i, row := range []struct {
		label string
		n     int64
	}{
		{"Uncached input", a.Input}, {"Generated tokens", generated},
	} {
		y := 435 + i*36
		w(`<text x="440" y="%d" class="c name">%s</text>`, y, row.label)
		value := comma64(row.n)
		size := fit(26, 210, func(size float64) float64 { return textWidth(value, size) })
		w(`<text x="800" y="%d" class="c end" font-size="%.1f">%s</text>`, y+1, size, value)
	}
	w(`<rect x="440" y="446" width="360" height="1" fill="%s"/>`, hair)

	// Only generated tokens form the bar. The blue portion is reasoning.
	share := "—"
	if generated == 0 {
		w(`<rect x="440" y="481" width="360" height="7" fill="%s"/>`, hair)
	} else {
		fraction := float64(a.Reasoning) / float64(generated)
		share = shareLabel(fraction)
		w(`<rect x="440" y="481" width="360" height="7" fill="%s"/>`, ink)
		w(`<rect x="440" y="481" width="%.2f" height="7" fill="%s"/>`, 360*fraction, blue)
	}
	w(`<rect x="440" y="502" width="9" height="9" fill="%s"/>`, blue)
	w(`<text x="457" y="513" class="c name">Reasoning</text>`)
	w(`<text x="718" y="513" class="m end">%s</text>`, comma64(a.Reasoning))
	w(`<text x="800" y="514" class="c end" font-size="23" style="fill:%s">%s</text>`, blue, esc(share))
	for i, col := range []struct{ label, value string }{
		{"TOOL CALLS", comma64(a.Tools)}, {"USER TURNS", comma64(a.Turns)}, {"AGENT TIME", durationLabel(a.ActiveMS)},
	} {
		x := 440 + i*124
		w(`<text x="%d" y="545" class="h">%s</text>`, x, col.label)
		w(`<text x="%d" y="582" class="c" font-size="%.1f">%s</text>`, x, fit(34, 110, func(size float64) float64 { return textWidth(col.value, size) }), col.value)
	}
	b.WriteString("</g>")
	return b.String()
}

func durationLabel(ms int64) string {
	if ms < 60000 {
		return fmt.Sprintf("%ds", ms/1000)
	}
	if ms < 3600000 {
		return fmt.Sprintf("%dm %02ds", ms/60000, ms/1000%60)
	}
	return fmt.Sprintf("%dh %02dm", ms/3600000, ms/60000%60)
}
