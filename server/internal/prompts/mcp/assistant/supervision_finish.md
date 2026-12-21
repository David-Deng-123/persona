{{if .Sota}}Supervision folds by default. Use visibility="user" for results or files without push. Else use "silent", restate the summary in one closing sentence and stop. Never empty (Gemini/Antigravity). Visible stays visible.{{else}}Finish a supervision turn only. Replies and files fold by default. Use visibility="user" to show verified results or files without a push. For visibility="silent", give a short summary, then restate it in one short closing sentence and stop. Gemini/Antigravity rejects empty replies. The line folds without push and the full turn stays expandable. A turn made visible by an owner alert, question or review request cannot go silent again.{{template "shared/mcp_language" .}}{{end}}

```json
{
  "type": "object",
  "required": ["visibility", "summary"],
  "properties": {
    "visibility": {"type": "string", "enum": ["silent", "user"]},
    "summary": {"type": "string", "minLength": 1, "maxLength": 1000}
  },
  "additionalProperties": false
}
```
