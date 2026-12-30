# contact-api: Contact form with an inbox

**[Example](https://sornisith.github.io/example/contact-api)**

Visitors send a message without a login. The owner reads it in the inbox or gets an email. A hidden field and a limit stop simple robots. Works with SQLite, PostgreSQL and MySQL.

## Configuration

```go
contact := contactapi.New(contactapi.Config{
	Router: r, DB: db.DB, Dialect: string(db.Dialect), Admin: perms.Require("contact", "manage"),
	OnMessage: func(ctx context.Context, m contactapi.Message) {
		_ = jobs.Add(ctx, "mail", mailapi.Message{To: "me@example.com", Subject: "Message from " + m.Name, Text: m.Text + "\n" + m.Email})
	},
})
err := contact.Init()
```

### Config

| Field | Type | Default |
| --- | --- | --- |
| `DB` | `*sql.DB` | required |
| `Router` | `gin.IRouter` | none = no routes |
| `Dialect` | `string` | `"sqlite"`, `"postgres"`, `"mysql"` |
| `Table` | `string` | `"nz_contact"` |
| `Prefix` | `string` | `"/api/contact"` |
| `Limit` | `gin.HandlerFunc` | `guardapi.Limit(1, 5)` |
| `Check` | `func(message *Message) error` | none; the error is shown to the visitor |
| `OnMessage` | `func(ctx, m Message)` | none |
| `Admin` | `gin.HandlerFunc` | none = no admin routes |
| `Logger` | `*slog.Logger` | `slog.Default()` |

## Custom

```go
jobs.Every("clean messages", 24*time.Hour, func(ctx context.Context) error {
	_, err := contact.Clean(ctx, 365*24*time.Hour)
	return err
})
```

## API

- `contactapi.New(config Config) *Module`, `(m *Module) Init() error`
- `Send(ctx, Message) (Message, error)`, `List(ctx, page) ([]Message, error)`
- `Done(ctx, id, done) error`, `Delete(ctx, id) error`, `Clean(ctx, age) (int64, error)`

## Endpoints

| Method | Path | Returns |
| --- | --- | --- |
| `POST` | `/api/contact` `{"name": "", "email": "", "phone": "", "subject": "", "text": ""}` | `{"ok": true}`; email or phone is required |
| `GET` | `/api/contact?page=1` | messages, open ones first |
| `PUT` | `/api/contact/:id` `{"done": true}` | `204` |
| `DELETE` | `/api/contact/:id` | `204` |

## In the page

```html
<input name="website" tabindex="-1" autocomplete="off" style="position:absolute;left:-99rem" aria-hidden="true">
```

A message with `website` filled in comes from a robot: it is not saved.
