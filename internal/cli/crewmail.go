package cli

import "yardr.dev/yardr/internal/store"

func answeredMailMark(from string, e store.Event) string {
	if answered := store.AnsweredSeq(e); answered != 0 {
		from = store.ReMark(from, answered)
		if preview, _ := e.Data["answered_preview"].(string); preview != "" {
			from += " (\"" + store.Letters(preview) + "\")"
		}
	}
	return from
}
