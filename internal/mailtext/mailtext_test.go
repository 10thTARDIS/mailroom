// SPDX-License-Identifier: AGPL-3.0-only

package mailtext

import (
	"regexp"
	"strings"
	"testing"
)

func TestClean(t *testing.T) {
	hostile := "Pay\u202Eexe.txt\u202C now\u200B\u200C\u200D\u2060\uFEFF\u00AD\u2066x\u2069\x00\x07\x1b[31m\r\nline2\tok\u2028end\U000E0041\u3164\uFE0F\u034F\U000E0100\u115F\uFFA0\u17B4\u180B"
	got := Clean(hostile)
	want := "Payexe.txt nowx[31m\nline2\tok\nend"
	if got != want {
		t.Fatalf("Clean = %q, want %q", got, want)
	}
	for _, r := range got {
		if isBidiControl(r) || (r < 0x20 && r != '\n' && r != '\t') {
			t.Fatalf("Clean left %U", r)
		}
	}
	if Clean("plain café, 日本語 ✓") != "plain café, 日本語 ✓" {
		t.Fatal("Clean changed ordinary text")
	}
}

func TestFromHTML(t *testing.T) {
	in := `<html><head><title>T</title><style>.x{color:red}</style></head><body>
	<p>Hello <b>there</b>,</p><div>second   line</div><ul><li>one</li><li>two</li></ul>
	<blockquote>quoted text</blockquote><script>alert(1)</script>a<br>b</body></html>`
	got := FromHTML(in)
	want := "Hello there,\n\nsecond line\n\n- one\n- two\n\nquoted text\na\nb"
	if got != want {
		t.Fatalf("FromHTML:\n got %q\nwant %q", got, want)
	}
}

// Text a person cannot see is dropped with its whole subtree (#853 review),
// and the visible text beside it survives (the positive control: a converter
// that dropped everything would pass the first half).
func TestFromHTMLDropsHiddenText(t *testing.T) {
	hidden := []string{
		`<div hidden>H1</div>`,
		`<span aria-hidden="TRUE">H2</span>`,
		`<div style="DISPLAY : none !important">H3 <b>nested</b></div>`,
		`<p style="visibility:hidden">H4</p>`,
		`<p style="color:red; opacity: 0">H5</p>`,
		`<p style="opacity:0.0">H6</p>`,
		`<p style="opacity:.0">H7</p>`,
		`<span style="font-size:0px">H8</span>`,
		`<span style="font-size: 0em">H9</span>`,
		`<span style="font-size:0%">H10</span>`,
		`<span style="font-size:0">H11</span>`,
		`<div style="max-height:0;overflow:hidden">H12</div>`,
		`<div style="width: 0px; overflow: hidden">H13</div>`,
		`<span style="color:transparent">H14</span>`,
		`<span style="color: rgba(0, 0, 0, 0)">H15</span>`,
		`<span style="visibility:collapse">H16</span>`,
		`<span style="font-size:1px">H17</span>`,
		`<span style="font: 1px/1 Arial">H18</span>`,
		`<div style="position:absolute; left:-9999px">H19</div>`,
		`<div style="text-indent: -5000px">H20</div>`,
		`<span style="color:#FFF">H21</span>`,
		`<font color="white">H22</font>`,
		`<table><tr><td bgcolor="#000000"><span style="color:black">H23</span></td></tr></table>`,
		`<div style="background:#fafafa"><p style="color: rgb(250, 250, 250)">H24</p></div>`,
	}
	in := "<p>Visible start.</p>" + strings.Join(hidden, "") +
		`<p style="opacity:0.5;font-size:10px;max-height:0">Faint but shown.</p>` +
		`<div style="background-color:navy"><p style="color:white">White on navy.</p></div>` +
		`<div style="background-color:navy"><p style="color:white;background:rgba(255,255,255,0)">On navy too.</p></div>` +
		`<div style="background:url(x.png)"><p style="color:white">White on a picture.</p></div>` +
		`<div style="background:#fff"><p style="color:white"><span style="color:black">Black again.</span></p></div>` +
		`<p style="margin-left:-10px;text-indent:-8px;font-size:0.9em">A hanging indent.</p><p>Visible end.</p>`
	got := FromHTML(in)
	if regexp.MustCompile(`H[0-9]+`).MatchString(got) {
		t.Errorf("hidden text leaked: %q", got)
	}
	if want := "Visible start.\n\nFaint but shown.\n\nWhite on navy.\n\nOn navy too.\n\nWhite on a picture.\n\nBlack again.\n\nA hanging indent.\n\nVisible end."; got != want {
		t.Fatalf("FromHTML = %q, want %q", got, want)
	}
}

func TestCap(t *testing.T) {
	s := strings.Repeat("é", 10) // 20 bytes
	got, cut := Cap(s, 5)
	if !cut || got != "éé" {
		t.Fatalf("Cap = %q, %v", got, cut)
	}
	if got, cut := Cap("abc", 5); cut || got != "abc" {
		t.Fatalf("Cap short = %q, %v", got, cut)
	}
}

// White text is a hidden message only when the page is white. A style block can give it
// another background, which this package can't work out, so the text is kept.
func TestWhiteTextWithAStyleBlock(t *testing.T) {
	const p = `<p class="b" style="color:white">Sale</p>`
	if got := FromHTML(p); got != "" {
		t.Errorf("white on a white page: %q", got)
	}
	if got := FromHTML(`<style>.b{background:navy}</style>` + p); got != "Sale" {
		t.Errorf("with a style block: %q", got)
	}
}

// Each of these is invisible on a white page, and each was once read as visible.
func TestInvisibleColors(t *testing.T) {
	for _, style := range []string{
		"color:#ffff", "color:#ffffffff", "color:#fff0", "color:rgb(100% 100% 100%)", "color:rgb(255 255 255 / 1)",
		"color:hsl(0, 0%, 100%)", "color:hsla(120,50%,50%,0)", "color:#fefefe", "color:snow",
		"color:white;color:nonsense", "color:white!important;color:black", "color:/**/white",
		"display:none;display:nonsense", "display:none ! important;display:block", "visibility:hidden;visibility:x",
		"font-size:0;font-size:big", "background:navy;color:navy", "background:no-repeat navy;color:#000080",
		"background-color:currentColor",
		"color:white;color:rgb(a,b,c)", "color:white;color:rgb(0x1p4,0,0)", "color:white;color:lab(x)", "color:white;color:var(x)",
		"font-size:0;font-size:12zz", "opacity:0;opacity:1px", "font-size:0;font-size:1 2",
		"font-size:0;font-size:-1px", "font-size:0e5px", "font-size:0dvw", "font-size:0;font-size:calc(x)", "opacity:0;opacity:max(",
		"opacity:0;opacity:calc(1)", "opacity:0.01", "opacity:3%", "color:white;color:color-mix(in x)", "color:white;color:rgb(calc(q),0,0)",
		"max-height:0;overflow:hidden;max-height:-5px",
		"max-height:0;overflow:hidden;max-height:auto", "height:0;overflow:hidden;height:none", "font-size:0;font-size:12.px",
		"font-size:0;font-size:12", "font-size:0;font-size:2dvw", "height:0;overflow:hidden;overflow:visible x", "height:0;overflow:visible hidden",
		"font-size:16px;font-size:0.01dvh", "height:100px;height:0.01dvh;overflow:hidden", "left:-9999px;left:0dvw", "height:0;overflow:clip",
		"height:0;overflow:auto", "height:0;overflow:hidden;overflow:visible\u00a0visible", "font-size:0;font-size:14px\u00a0",
		"display:none;display:bloc\u212a", "font-size:0;font-size:2rex",
		"font:1px Caf\u00e9", "font:0em x", "height:calc(100% - 20px);overflow:hidden", "width:calc(100% - 900px);overflow:hidden", "color:white;color:hwb(0,0%,100%)", "color:hwb(0 900% 0%)",
		"font-size:min(1px,2px)", "font-size:min(1e-9px,5px)", "height:calc(9px - 9px);overflow:hidden", "height:min(0.01px,9px);overflow:hidden",
		"color:navy;background:navy;background:white caf\u00e9", "font:1px a;font:14px\u00a0x b", "font:calc(0px) x", "color:black;color:hwb(0 100% 0%)", "color:black;color:lab(100% 0 0)", "color:var(--x)",
		"font-size:calc(0px)", "font-size:min(0px, 1px)", "font-size:calc(9px - 9px)", "opacity:calc(0)", "left:calc(-9999px)", "left:calc(0px - 9999px)",
		"height:calc(0px);overflow:hidden", "background:lab(0% 0 0)", "color:#fff;background:linear-gradient(white, white)", "color:#fff;background:linear-gradient(x)", "background:navy 5;color:white",
	} {
		if got := FromHTML(`<p>Seen.</p><p style="` + style + `">secret</p>`); got != "Seen." {
			t.Errorf("%s: %q", style, got)
		}
	}
	if got := FromHTML(`<table bgcolor="000080"><tr><td><font color="navy">secret</font>Seen.</td></tr></table>`); strings.Contains(got, "secret") {
		t.Errorf("color attributes: %q", got)
	}
	for _, style := range []string{
		"color:gray", "color:nonsense", "background:navy;color:white", "background:url(x);color:white", "background:#fff url(x) no-repeat center / cover", `font-family:"\\@Arial";color:black`,
		"color:black!important;color:white", "display:none;display:block", "color:hsl(0,0%,40%)", "font:14px Caf\u00e9",
		"margin-left:calc(50% - 320px)", "width:calc(100% - 20px);overflow:hidden", "font-size:clamp(14px, 2vw, 18px)",
		"background-color:navy;background:none",
		"font-size:0;font-size:14px", "height:0;overflow:visible", "font-family:Caf\u00e9;color:black", "font-size:2dvw", "opacity:0;opacity:1", "font-size:1e1px", "color:white;color:rgb(0,0,0)",
	} {
		if got := FromHTML(`<p style="` + style + `">seen</p>`); got != "seen" {
			t.Errorf("%s: %q, want it read", style, got)
		}
	}
}

func TestColorsNobodyCanBeSureOf(t *testing.T) {
	for _, in := range []string{
		// Over a picture nothing is hidden, but the color goes on inside.
		`<div style="background:url(x);color:lab(100% 0 0)">Seen.<p style="background:white">secret</p></div>`,
		// Without the second background, the first one is still there.
		`<div style="background:navy">Seen.<p style="background:white caf\u00e9;color:navy">secret</p></div>`,
		"<div style=\"background:navy\">Seen.<p style=\"background:white caf\u00e9;color:navy\">secret</p></div>",
		`<div style="background:navy">Seen.<p style="background:white url(x) bogus;color:navy">secret</p></div>`,
		`<div style="background:navy">Seen.<p style="background:white white;color:navy">secret</p></div>`,
		`<div style="background:navy">Seen.<p style="background:foo(1) white;color:navy">secret</p></div>`,
		`<div>Seen.<p style="background:white 5 5;background-color:navy;color:navy">secret</p></div>`,
		`<div style="background:navy"><p style="color:white">Seen.</p><p style="background:white calc(0px) 0;color:white">secret</p></div>`,
		`<div style="background:navy"><p style="color:white">Seen.</p><p style="background:none,white;color:white">secret</p></div>`,
		`<div style="background:navy"><p style="color:white">Seen.</p><p style="background:wh\69te;color:white">secret</p></div>`,
		`<div>Seen.<p style="col\6fr:white">secret</p></div>`,
		`<div>Seen.<p style="color:lab(1 1 1);background:lab(2 2 2)">secret</p></div>`,
		`<div style="background:navy"><p style="color:white">Seen.</p><p style="color:navy">secret</p></div>`,
	} {
		if got := FromHTML(in); !strings.Contains(got, "Seen.") && !strings.Contains(in, `navy">Seen`) || strings.Contains(got, "secret") {
			t.Errorf("%s: %q", in, got)
		}
	}
	// Many uncertain colors do not take long, and end as hidden.
	deep := strings.Repeat(`<div style="color:lab(1 2 3);background:lab(3 2 1);color:red;color:lab(2 2 2)">`, 200)
	if got := FromHTML(deep + "secret"); got != "" {
		t.Errorf("deep: %q", got)
	}
}
