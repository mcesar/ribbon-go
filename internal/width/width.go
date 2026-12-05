// Package width gives the display width of characters and strings in terminal columns. Its
// tables and rules are those of the Rust crate unicode-width 0.2.3, without the "cjk" feature.
package width

import (
	"slices"
	"sort"
)

// info is what a character tells the one before it in a string.
type info uint16

const (
	infoDefault                              info = 0
	infoLineFeed                             info = 0b0000000000000001
	infoEmojiModifier                        info = 0b0000000000000010
	infoRegionalIndicator                    info = 0b0000000000000011
	infoSeveralRegionalIndicator             info = 0b0000000000000100
	infoEmojiPresentation                    info = 0b0000000000000101
	infoZwjEmojiPresentation                 info = 0b0001000000000110
	infoVs16ZwjEmojiPresentation             info = 0b1001000000000110
	infoKeycapZwjEmojiPresentation           info = 0b0001000000000111
	infoVs16KeycapZwjEmojiPresentation       info = 0b1001000000000111
	infoRegionalIndicatorZwjPresentation     info = 0b0000000000001001
	infoEvenRegionalIndicatorZwjPresentation info = 0b0000000000001010
	infoOddRegionalIndicatorZwjPresentation  info = 0b0000000000001011
	infoTagEndZwjEmojiPresentation           info = 0b0000000000010000
	infoTagD1EndZwjEmojiPresentation         info = 0b0000000000010001
	infoTagD2EndZwjEmojiPresentation         info = 0b0000000000010010
	infoTagD3EndZwjEmojiPresentation         info = 0b0000000000010011
	infoTagA1EndZwjEmojiPresentation         info = 0b0000000000011001
	infoTagA2EndZwjEmojiPresentation         info = 0b0000000000011010
	infoTagA3EndZwjEmojiPresentation         info = 0b0000000000011011
	infoTagA4EndZwjEmojiPresentation         info = 0b0000000000011100
	infoTagA5EndZwjEmojiPresentation         info = 0b0000000000011101
	infoTagA6EndZwjEmojiPresentation         info = 0b0000000000011110
	infoKiratRaiVowelSignE                   info = 0b0000000000100000
	infoKiratRaiVowelSignAi                  info = 0b0000000000100001
	infoVariationSelector123                 info = 0b0000001000000000
	infoVariationSelector15                  info = 0b0100000000000000
	infoVariationSelector16                  info = 0b1000000000000000
	infoJoiningGroupAlef                     info = 0b0011000011111111
	infoCombiningLongSolidusOverlay          info = 0b0011110011111111
	infoSolidusOverlayAlef                   info = 0b0011100011111111
	infoHebrewLetterLamed                    info = 0b0011100000000000
	infoZwjHebrewLetterLamed                 info = 0b0011110000000000
	infoBugineseLetterYa                     info = 0b0011100000000001
	infoZwjBugineseLetterYa                  info = 0b0011110000000001
	infoBugineseVowelSignIZwjLetterYa        info = 0b0011110000000010
	infoTifinaghConsonant                    info = 0b0011100000000011
	infoZwjTifinaghConsonant                 info = 0b0011110000000011
	infoTifinaghJoinerConsonant              info = 0b0011110000000100
	infoLisuToneLetterMyaNaJeu               info = 0b0011110000000101
	infoOldTurkicLetterOrkhonI               info = 0b0011100000000110
	infoZwjOldTurkicLetterOrkhonI            info = 0b0011110000000110
	infoKhmerCoengEligibleLetter             info = 0b0011110000000111
)

const ligatureTransparentMask info = 0b0010_0000_0000_0000

func (i info) isLigatureTransparent() bool {
	return i&0b0000_1000_0000_0000 == 0b0000_1000_0000_0000
}

func (i info) setZwjBit() info {
	return i | 0b0000_0100_0000_0000
}

func (i info) isEmojiPresentation() bool {
	return i&infoVariationSelector16 == infoVariationSelector16
}

func (i info) isZwjEmojiPresentation() bool {
	return i&0b1011_0000_0000_0000 == 0b1001_0000_0000_0000
}

func (i info) setEmojiPresentation() info {
	if i&ligatureTransparentMask == ligatureTransparentMask || i&0b1001_0000_0000_0000 == 0b0001_0000_0000_0000 {
		return i | infoVariationSelector16&^infoVariationSelector15&^infoVariationSelector123
	}
	return infoVariationSelector16
}

func (i info) unsetEmojiPresentation() info {
	if i&ligatureTransparentMask == ligatureTransparentMask {
		return i &^ infoVariationSelector16
	}
	return infoDefault
}

func (i info) isTextPresentation() bool {
	return i&infoVariationSelector15 == infoVariationSelector15
}

func (i info) setTextPresentation() info {
	if i&ligatureTransparentMask == ligatureTransparentMask {
		return i | infoVariationSelector15&^infoVariationSelector16&^infoVariationSelector123
	}
	return infoVariationSelector15
}

func (i info) unsetTextPresentation() info {
	return i &^ infoVariationSelector15
}

func (i info) isVs123() bool {
	return i&infoVariationSelector123 == infoVariationSelector123
}

func (i info) setVs123() info {
	if i&ligatureTransparentMask == ligatureTransparentMask {
		return i | infoVariationSelector123&^infoVariationSelector15&^infoVariationSelector16
	}
	return infoVariationSelector123
}

func (i info) unsetVs123() info {
	return i &^ infoVariationSelector123
}

// lookup finds the run of a code point.
func lookup(c rune) run {
	return runs[sort.Search(len(runs), func(i int) bool { return runs[i].Start > c })-1]
}

func lookupWidth(c rune) (int, info) {
	r := lookup(c)
	return int(r.Width), info(r.Info)
}

func hasFlag(c rune, flag uint8) bool {
	return lookup(c).Flags&flag != 0
}

// Char is the width of a character in columns, and false for a control character.
func Char(c rune) (int, bool) {
	if c < 0x7F {
		if c >= 0x20 {
			return 1, true
		}
		return 0, false
	} else if c >= 0xA0 {
		w, _ := lookupWidth(c)
		return w, true
	}
	return 0, false
}

// CharOr0 is Char with 0 for a control character.
func CharOr0(c rune) int {
	w, _ := Char(c)
	return w
}

// String is the width of a string in columns. Unlike the sum of Char, it counts control
// characters as one column, "\r\n" as one, and handles emoji and other sequences.
func String(s string) int {
	chars := []rune(s)
	sum := 0
	next := infoDefault
	for _, char := range slices.Backward(chars) {
		var add int
		add, next = widthInString(char, next)
		sum += add
	}
	return sum
}

func isRegionalIndicator(c rune) bool {
	return c >= 0x1F1E6 && c <= 0x1F1FF
}

func isTagLetter(c rune) bool {
	return c >= 0xE0061 && c <= 0xE007A
}

func isTagDigit(c rune) bool {
	return c >= 0xE0030 && c <= 0xE0039
}

func isTifinaghLetter(c rune) bool {
	return c >= 0x2D31 && c <= 0x2D65 || c == 0x2D6F
}

// widthInString is the width a character adds in a string, given what the characters after
// it said, and what it says.
func widthInString(c rune, nextInfo info) (int, info) {
	if nextInfo.isEmojiPresentation() {
		if hasFlag(c, flagStartsEmojiPresentationSeq) {
			if nextInfo.isZwjEmojiPresentation() {
				return 0, infoEmojiPresentation
			}
			return 2, infoEmojiPresentation
		}
		nextInfo = nextInfo.unsetEmojiPresentation()
	}

	if c <= 0xA0 {
		switch {
		case c == '\n':
			return 1, infoLineFeed
		case c == '\r' && nextInfo == infoLineFeed:
			return 0, infoDefault
		default:
			return 1, infoDefault
		}
	}

	if nextInfo != infoDefault {
		if c == 0xFE0F {
			return 0, nextInfo.setEmojiPresentation()
		}
		if c == 0xFE01 {
			return 0, nextInfo.setVs123()
		}
		if c == 0xFE0E {
			return 0, nextInfo.setTextPresentation()
		}
		if nextInfo.isTextPresentation() {
			if hasFlag(c, flagStartsNonIdeographicTextPresentationSeq) {
				return 1, infoDefault
			}
			nextInfo = nextInfo.unsetTextPresentation()
		}
		if nextInfo.isVs123() {
			if c == 0x2018 || c == 0x2019 || c == 0x201C || c == 0x201D {
				return 2, infoDefault
			}
			nextInfo = nextInfo.unsetVs123()
		}
		if nextInfo.isLigatureTransparent() {
			if c == 0x200D {
				return 0, nextInfo.setZwjBit()
			} else if hasFlag(c, flagLigatureTransparent) {
				return 0, nextInfo
			}
		}

		switch {
		case nextInfo == infoJoiningGroupAlef && hasFlag(c, flagJoiningGroupLam):
			return 0, infoDefault
		case nextInfo == infoJoiningGroupAlef && hasFlag(c, flagTransparentZeroWidth):
			return 0, infoJoiningGroupAlef
		case nextInfo == infoZwjHebrewLetterLamed && c == 0x05D0:
			return 0, infoDefault
		case nextInfo == infoKhmerCoengEligibleLetter && c == 0x17D2:
			return -1, infoDefault
		case nextInfo == infoZwjBugineseLetterYa && c == 0x1A17:
			return 0, infoBugineseVowelSignIZwjLetterYa
		case nextInfo == infoBugineseVowelSignIZwjLetterYa && c == 0x1A15:
			return 0, infoDefault
		case (nextInfo == infoTifinaghConsonant || nextInfo == infoZwjTifinaghConsonant) && c == 0x2D7F:
			return 1, infoTifinaghJoinerConsonant
		case nextInfo == infoZwjTifinaghConsonant && isTifinaghLetter(c):
			return 0, infoDefault
		case nextInfo == infoTifinaghJoinerConsonant && isTifinaghLetter(c):
			return -1, infoDefault
		case nextInfo == infoLisuToneLetterMyaNaJeu && c >= 0xA4F8 && c <= 0xA4FB:
			return 0, infoDefault
		case nextInfo == infoZwjOldTurkicLetterOrkhonI && c == 0x10C32:
			return 0, infoDefault
		case nextInfo == infoEmojiModifier && hasFlag(c, flagEmojiModifierBase):
			return 0, infoEmojiPresentation
		case (nextInfo == infoRegionalIndicator || nextInfo == infoSeveralRegionalIndicator) && isRegionalIndicator(c):
			return 1, infoSeveralRegionalIndicator
		case (nextInfo == infoEmojiPresentation || nextInfo == infoSeveralRegionalIndicator || nextInfo == infoEvenRegionalIndicatorZwjPresentation || nextInfo == infoOddRegionalIndicatorZwjPresentation || nextInfo == infoEmojiModifier) && c == 0x200D:
			return 0, infoZwjEmojiPresentation
		case nextInfo == infoZwjEmojiPresentation && c == 0x20E3:
			return 0, infoKeycapZwjEmojiPresentation
		case nextInfo == infoVs16ZwjEmojiPresentation && hasFlag(c, flagStartsEmojiPresentationSeq):
			return 0, infoEmojiPresentation
		case nextInfo == infoVs16KeycapZwjEmojiPresentation && (c >= '0' && c <= '9' || c == '#' || c == '*'):
			return 0, infoEmojiPresentation
		case nextInfo == infoZwjEmojiPresentation && isRegionalIndicator(c):
			return 1, infoRegionalIndicatorZwjPresentation
		case (nextInfo == infoRegionalIndicatorZwjPresentation || nextInfo == infoOddRegionalIndicatorZwjPresentation) && isRegionalIndicator(c):
			return -1, infoEvenRegionalIndicatorZwjPresentation
		case nextInfo == infoEvenRegionalIndicatorZwjPresentation && isRegionalIndicator(c):
			return 3, infoOddRegionalIndicatorZwjPresentation
		case nextInfo == infoZwjEmojiPresentation && c >= 0x1F3FB && c <= 0x1F3FF:
			return 0, infoEmojiModifier
		case nextInfo == infoZwjEmojiPresentation && c == 0xE007F:
			return 0, infoTagEndZwjEmojiPresentation
		case nextInfo == infoTagEndZwjEmojiPresentation && isTagLetter(c):
			return 0, infoTagA1EndZwjEmojiPresentation
		case nextInfo == infoTagA1EndZwjEmojiPresentation && isTagLetter(c):
			return 0, infoTagA2EndZwjEmojiPresentation
		case nextInfo == infoTagA2EndZwjEmojiPresentation && isTagLetter(c):
			return 0, infoTagA3EndZwjEmojiPresentation
		case nextInfo == infoTagA3EndZwjEmojiPresentation && isTagLetter(c):
			return 0, infoTagA4EndZwjEmojiPresentation
		case nextInfo == infoTagA4EndZwjEmojiPresentation && isTagLetter(c):
			return 0, infoTagA5EndZwjEmojiPresentation
		case nextInfo == infoTagA5EndZwjEmojiPresentation && isTagLetter(c):
			return 0, infoTagA6EndZwjEmojiPresentation
		case (nextInfo == infoTagEndZwjEmojiPresentation || nextInfo == infoTagA1EndZwjEmojiPresentation || nextInfo == infoTagA2EndZwjEmojiPresentation || nextInfo == infoTagA3EndZwjEmojiPresentation || nextInfo == infoTagA4EndZwjEmojiPresentation) && isTagDigit(c):
			return 0, infoTagD1EndZwjEmojiPresentation
		case nextInfo == infoTagD1EndZwjEmojiPresentation && isTagDigit(c):
			return 0, infoTagD2EndZwjEmojiPresentation
		case nextInfo == infoTagD2EndZwjEmojiPresentation && isTagDigit(c):
			return 0, infoTagD3EndZwjEmojiPresentation
		case (nextInfo == infoTagA3EndZwjEmojiPresentation || nextInfo == infoTagA4EndZwjEmojiPresentation || nextInfo == infoTagA5EndZwjEmojiPresentation || nextInfo == infoTagA6EndZwjEmojiPresentation || nextInfo == infoTagD3EndZwjEmojiPresentation) && c == 0x1F3F4:
			return 0, infoEmojiPresentation
		case nextInfo == infoZwjEmojiPresentation && info(lookup(c).Info) == infoEmojiPresentation:
			return 0, infoEmojiPresentation
		case nextInfo == infoKiratRaiVowelSignE && c == 0x16D63:
			return 0, infoDefault
		case nextInfo == infoKiratRaiVowelSignE && c == 0x16D67:
			return 0, infoKiratRaiVowelSignAi
		case nextInfo == infoKiratRaiVowelSignE && c == 0x16D68:
			return 1, infoKiratRaiVowelSignE
		case nextInfo == infoKiratRaiVowelSignE && c == 0x16D69:
			return 0, infoDefault
		case nextInfo == infoKiratRaiVowelSignAi && c == 0x16D63:
			return 0, infoDefault
		}
	}

	return lookupWidth(c)
}
