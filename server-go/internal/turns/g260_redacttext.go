package turns

// RedactSecretText is secretRedaction.ts redactSecrets(text) for a text Go
// writes outside a turn (a conversation snapshot a background run reads).
// The masks name references in Go's store, which Node adopts as it does a
// tool result's (adoptGoSecretRefs). ok is false where the text is Node's to
// mask: the kill switch ALMA_NODE_SECRET_REDACT=1 with a secret in it, or a
// mask Go cannot write as Node does.
func RedactSecretText(text string) (string, bool) {
	if astralSecretRisk(text) {
		return text, false
	}
	if !secretRedactInGo() {
		return text, !containsSecret(text)
	}
	return redactSecretText(text)
}
