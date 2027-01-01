{{if .Sota}}id="a" view=full
ids=["a","b"] no view{{else}}{{if eq .Lang "ja"}}ID で状態・基準・進捗を確認。full で完全なメモと履歴。ID 不明は task_list。
{{else if eq .Lang "en"}}Read task state, criteria and progress. Use full for notes and history. Find IDs with task_list.
{{end}}id="a", view="full" (default summary)
Summary: if_snapshot="" requests snapshot. Reuse it for unchanged.
ids=["a","b"] compact, no view or if_snapshot{{end}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "properties": {
    "id": {"type": "string"},
    "ids": {"type": "array", "items": {"type": "string"}, "maxItems": 20},
    "if_snapshot": {"type": "string"},
    "view": {"type": "string", "enum": ["summary", "full"]}
  }
}
```
