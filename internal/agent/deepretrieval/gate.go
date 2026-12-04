package deepretrieval

import "regexp"

var chunkHandlePattern = regexp.MustCompile(`chunk://[0-9]+`)

// extractChunkHandles returns unique chunk handles mentioned in a draft.
func extractChunkHandles(draft string) []string {
	matches := chunkHandlePattern.FindAllString(draft, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(matches))
	out := make([]string, 0, len(matches))
	for _, handle := range matches {
		if _, ok := seen[handle]; ok {
			continue
		}
		seen[handle] = struct{}{}
		out = append(out, handle)
	}
	return out
}
