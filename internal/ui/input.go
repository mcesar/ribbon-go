package ui

import (
	uv "github.com/charmbracelet/ultraviolet"
)

// This file is the keys and the mouse, as ultraviolet decodes them.

// keypad keys act as the main keys.
var keypad = map[rune]rune{
	uv.KeyKpEnter: uv.KeyEnter, uv.KeyKpLeft: uv.KeyLeft, uv.KeyKpRight: uv.KeyRight, uv.KeyKpUp: uv.KeyUp,
	uv.KeyKpDown: uv.KeyDown, uv.KeyKpHome: uv.KeyHome, uv.KeyKpEnd: uv.KeyEnd, uv.KeyKpPgUp: uv.KeyPgUp,
	uv.KeyKpPgDown: uv.KeyPgDown, uv.KeyKpDelete: uv.KeyDelete, uv.KeyKpInsert: uv.KeyInsert,
}

// normalized gives a keypad key as its main key, and a shifted character as the character
// itself: Shift-k is "K", without Shift.
func normalized(e uv.Event) uv.Event {
	k, ok := e.(uv.KeyPressEvent)
	if !ok {
		return e
	}
	if code, ok := keypad[k.Code]; ok {
		k.Code = code
	}
	if k.ShiftedCode != 0 && k.Mod.Contains(uv.ModShift) {
		k.Code, k.ShiftedCode = k.ShiftedCode, 0
		k.Mod &^= uv.ModShift
	}
	return k
}

func ctrl(k uv.Key) bool  { return k.Mod.Contains(uv.ModCtrl) }
func alt(k uv.Key) bool   { return k.Mod.Contains(uv.ModAlt) }
func shift(k uv.Key) bool { return k.Mod.Contains(uv.ModShift) }

// plainTab is Tab without Shift; backTab is Shift-Tab.
func plainTab(k uv.Key) bool { return k.Code == uv.KeyTab && !shift(k) }
func backTab(k uv.Key) bool  { return k.Code == uv.KeyTab && shift(k) }

// keyOf is the key of a key press, and false for other events.
func keyOf(e uv.Event) (uv.Key, bool) {
	k, ok := e.(uv.KeyPressEvent)
	return uv.Key(k), ok
}

// press is a key with no modifiers, as if typed.
func press(code rune) uv.Key { return uv.Key{Code: code} }
