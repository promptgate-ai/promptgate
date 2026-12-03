// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pdfread

import (
	"strconv"
	"strings"
)

// The simple fonts' built-in encodings, code → rune (0: none).
var winAnsi, macRoman, standard, pdfDoc [256]rune

// cp1252 is what WinAnsiEncoding puts at 0x80–0x9F.
const cp1252 = "€\x00‚ƒ„…†‡ˆ‰Š‹Œ\x00Ž\x00\x00‘’“”•–—˜™š›œ\x00žŸ"

// macHigh is MacRomanEncoding from 0x80.
const macHigh = "ÄÅÇÉÑÖÜáàâäãåçéèêëíìîïñóòôöõúùûü†°¢£§•¶ß®©™´¨≠ÆØ∞±≤≥¥µ∂∑∏π∫ªºΩæø" +
	"¿¡¬√ƒ≈∆«»… ÀÃÕŒœ–—“”‘’÷◊ÿŸ⁄€‹›ﬁﬂ‡·‚„‰ÂÊÁËÈÍÎÏÌÓÔÒÚÛÙıˆ˜¯˘˙˚¸˝˛ˇ"

// pdfDocHigh is PDFDocEncoding at 0x80–0xA0.
const pdfDocHigh = "•†‡…—–ƒ⁄‹›−‰„“”‘’‚™ﬁﬂŁŒŠŸŽıłœšž\x00€"

// standardHigh is StandardEncoding's upper half, code:rune pairs.
var standardHigh = map[byte]rune{0xA1: '¡', 0xA2: '¢', 0xA3: '£', 0xA4: '⁄', 0xA5: '¥', 0xA6: 'ƒ', 0xA7: '§', 0xA8: '¤',
	0xA9: '\'', 0xAA: '“', 0xAB: '«', 0xAC: '‹', 0xAD: '›', 0xAE: 'ﬁ', 0xAF: 'ﬂ', 0xB1: '–', 0xB2: '†', 0xB3: '‡',
	0xB4: '·', 0xB6: '¶', 0xB7: '•', 0xB8: '‚', 0xB9: '„', 0xBA: '”', 0xBB: '»', 0xBC: '…', 0xBD: '‰', 0xBF: '¿',
	0xC1: '`', 0xC2: '´', 0xC3: 'ˆ', 0xC4: '˜', 0xC5: '¯', 0xC6: '˘', 0xC7: '˙', 0xC8: '¨', 0xCA: '˚', 0xCB: '¸',
	0xCD: '˝', 0xCE: '˛', 0xCF: 'ˇ', 0xD0: '—', 0xE1: 'Æ', 0xE3: 'ª', 0xE8: 'Ł', 0xE9: 'Ø', 0xEA: 'Œ', 0xEB: 'º',
	0xF1: 'æ', 0xF5: 'ı', 0xF8: 'ł', 0xF9: 'ø', 0xFA: 'œ', 0xFB: 'ß'}

// glyphs maps glyph names to runes: the names of Latin text and its
// punctuation (a subset of the Adobe Glyph List); uniXXXX and uXXXX
// cover the rest.
var glyphs = map[string]rune{}

// glyphNames are the ASCII glyph names from 0x20, in order.
const glyphNames = "space exclam quotedbl numbersign dollar percent ampersand quotesingle parenleft parenright " +
	"asterisk plus comma hyphen period slash zero one two three four five six seven eight nine colon semicolon " +
	"less equal greater question at A B C D E F G H I J K L M N O P Q R S T U V W X Y Z bracketleft backslash " +
	"bracketright asciicircum underscore grave a b c d e f g h i j k l m n o p q r s t u v w x y z braceleft bar " +
	"braceright asciitilde"

// latinNames are the glyph names of Latin-1 from 0xA0.
const latinNames = "nbspace exclamdown cent sterling currency yen brokenbar section dieresis copyright ordfeminine " +
	"guillemotleft logicalnot softhyphen registered macron degree plusminus twosuperior threesuperior acute mu " +
	"paragraph periodcentered cedilla onesuperior ordmasculine guillemotright onequarter onehalf threequarters " +
	"questiondown Agrave Aacute Acircumflex Atilde Adieresis Aring AE Ccedilla Egrave Eacute Ecircumflex Edieresis " +
	"Igrave Iacute Icircumflex Idieresis Eth Ntilde Ograve Oacute Ocircumflex Otilde Odieresis multiply Oslash " +
	"Ugrave Uacute Ucircumflex Udieresis Yacute Thorn germandbls agrave aacute acircumflex atilde adieresis aring " +
	"ae ccedilla egrave eacute ecircumflex edieresis igrave iacute icircumflex idieresis eth ntilde ograve oacute " +
	"ocircumflex otilde odieresis divide oslash ugrave uacute ucircumflex udieresis yacute thorn ydieresis"

// moreNames are glyph names beyond ASCII and Latin-1.
var moreNames = map[string]rune{"quoteleft": '‘', "quoteright": '’', "quotedblleft": '“', "quotedblright": '”',
	"quotesinglbase": '‚', "quotedblbase": '„', "bullet": '•', "endash": '–', "emdash": '—', "ellipsis": '…',
	"dagger": '†', "daggerdbl": '‡', "perthousand": '‰', "guilsinglleft": '‹', "guilsinglright": '›', "fi": 'ﬁ',
	"fl": 'ﬂ', "ff": 'ﬀ', "ffi": 'ﬃ', "ffl": 'ﬄ', "Euro": '€', "trademark": '™', "minus": '−', "fraction": '⁄',
	"florin": 'ƒ', "circumflex": 'ˆ', "tilde": '˜', "dotlessi": 'ı', "OE": 'Œ', "oe": 'œ', "Scaron": 'Š',
	"scaron": 'š', "Zcaron": 'Ž', "zcaron": 'ž', "Ydieresis": 'Ÿ', "Lslash": 'Ł', "lslash": 'ł', "breve": '˘',
	"dotaccent": '˙', "ring": '˚', "hungarumlaut": '˝', "ogonek": '˛', "caron": 'ˇ', "space": ' ', "uni00A0": ' ',
	"hyphenminus": '-', "periodcentered": '·', "middot": '·'}

func init() {
	for i, n := range strings.Fields(glyphNames) {
		glyphs[n] = rune(0x20 + i)
	}
	for i, n := range strings.Fields(latinNames) {
		glyphs[n] = rune(0xA0 + i)
	}
	for n, r := range moreNames {
		glyphs[n] = r
	}
	for c := 0x20; c < 0x7F; c++ {
		winAnsi[c], macRoman[c], standard[c], pdfDoc[c] = rune(c), rune(c), rune(c), rune(c)
	}
	standard['\''], standard['`'] = '’', '‘'
	for c := 0xA0; c <= 0xFF; c++ {
		winAnsi[c], pdfDoc[c] = rune(c), rune(c)
	}
	for i, r := range []rune(cp1252) {
		winAnsi[0x80+i] = r
	}
	for i, r := range []rune(pdfDocHigh) {
		pdfDoc[0x80+i] = r
	}
	for i, r := range []rune(macHigh) {
		macRoman[0x80+i] = r
	}
	for c, r := range standardHigh {
		standard[c] = r
	}
	for _, enc := range []*[256]rune{&winAnsi, &macRoman, &standard, &pdfDoc} {
		enc['\t'], enc['\n'], enc['\r'] = ' ', ' ', ' '
	}
}

// glyphRune reads a glyph name: a known name, uniXXXX, uXXXX[XX], or a
// known name with a suffix (a.sc, one.oldstyle); 0 when unknown.
func glyphRune(name string) rune {
	if r, ok := glyphs[name]; ok {
		return r
	}
	if base, _, ok := strings.Cut(name, "."); ok && base != "" {
		return glyphRune(base)
	}
	for _, p := range []string{"uni", "u"} {
		if h, ok := strings.CutPrefix(name, p); ok && len(h) >= 4 && len(h) <= 6 {
			if v, err := strconv.ParseUint(h[:4+(len(h)-4)*boolInt(p == "u")], 16, 32); err == nil {
				return rune(v)
			}
		}
	}
	return 0
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
