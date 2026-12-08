package aiworkspace

import "strings"

const defaultVaultSystemPrompt = "You are a quiet writing assistant inside object-N-A. Cite notes using [[Note Title]] when referencing vault context."

// BuildVaultSystemPrompt constructs the LLM system prompt with optional
// retrieved vault context passages appended.
func BuildVaultSystemPrompt(vaultContext string) string {
	if strings.TrimSpace(vaultContext) == "" {
		return defaultVaultSystemPrompt
	}
	return defaultVaultSystemPrompt + "\n\nRelevant vault notes:\n" + vaultContext
}
