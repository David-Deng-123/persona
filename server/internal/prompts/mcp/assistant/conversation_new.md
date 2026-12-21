Open a requested chat (self-contained text, active tier/alias). Get ID and preset. Set task only for explicit independent tasks (bound first, scoped shared memory). Reports via conversation_send; one notice on failure/silence. Honor read-only refusals.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": [
    "text"
  ],
  "properties": {
    "task": {
      "type": "boolean"
    },
    "text": {
      "type": "string"
    },
    "machine_id": {
      "type": "string"
    },
    "tags": {
      "type": "array",
      "items": {
        "type": "string"
      },
      "description": "Only if asked; max 10 tags, 32 chars each"
    },
    "tier": {
      "type": "string"
    },
    "pin": {
      "type": "boolean",
      "description": "Request direction approval after turn one"
    },
    "quote": {
      "type": "string",
      "description": "“latest”, a message ID or the owner’s exact words"
    }
  }
}
```
