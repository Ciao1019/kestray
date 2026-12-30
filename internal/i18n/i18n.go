// Package i18n says Kestray's interface in the language the reader picked.
// The interface is written in Simplified Chinese: T looks each message up in
// the language shown and falls back to the Chinese where a translation is
// missing. It does not depend on the UI, so every package can use it.
package i18n

import (
	"strings"
	"sync/atomic"
)

const (
	Chinese = "zh-Hans"
	English = "en"
)

// Languages are the languages the interface is written in, by BCP 47 tag,
// its own language first.
var Languages = []string{Chinese, English}

var english atomic.Bool

// SetLanguage shows the interface in English for any "en" tag and in
// Simplified Chinese otherwise.
func SetLanguage(tag string) {
	english.Store(strings.HasPrefix(strings.ToLower(tag), "en"))
}

// Language is the tag of the language shown.
func Language() string {
	if english.Load() {
		return English
	}
	return Chinese
}

// T says the message zh, written in Simplified Chinese, in the language shown.
func T(zh string) string {
	if english.Load() {
		if s, ok := en[zh]; ok {
			return s
		}
	}
	return zh
}

// TC is T for a message whose translation depends on where it is shown, as
// "启动" names both an action and a group of settings.
func TC(context, zh string) string {
	if english.Load() {
		if s, ok := enIn[context][zh]; ok {
			return s
		}
	}
	return T(zh)
}

// Pick chooses the language to show from those the reader prefers, most
// preferred first: the first that is Chinese or English, else English.
func Pick(preferred []string) string {
	for _, tag := range preferred {
		tag = strings.ToLower(tag)
		if strings.HasPrefix(tag, "zh") {
			return Chinese
		}
		if strings.HasPrefix(tag, "en") {
			return English
		}
	}
	return English
}
