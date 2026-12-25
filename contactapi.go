// Package contactapi:
//
//	contact := contactapi.New(contactapi.Config{Router: r, DB: db.DB, Dialect: string(db.Dialect), Admin: perms.Require("contact", "manage"), OnMessage: sendMail})
//	err := contact.Init()
//
// Routes: POST /api/contact  admin: GET /api/contact  PUT DELETE /api/contact/:id
// Custom: Config{Check: ownRules, Limit: guardapi.Limit(1, 3)}
package contactapi

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"

	dbtable "github.com/SORNISITH/db-table"
	guardapi "github.com/SORNISITH/guard-api"
	"github.com/gin-gonic/gin"
)

// Message [Public]: a message of a visitor.
type Message struct {
	ID        string `json:"id" db:"id,key,size=40"`
	Name      string `json:"name" db:"name,size=100"`
	Email     string `json:"email" db:"email,size=254"` // email or phone is required
	Phone     string `json:"phone" db:"phone,size=30"`
	Subject   string `json:"subject" db:"subject,size=200"`
	Text      string `json:"text" db:"text"`
	Done      bool   `json:"done" db:"done"`
	CreatedAt int64  `json:"created_at" db:"created_at,index"`
}

// Config [Public]: settings and dependencies.
type Config struct {
	Router    gin.IRouter                          // r, or nil -> no routes
	DB        *sql.DB                              // required
	Dialect   string                               // "sqlite" (default) | "postgres" | "mysql"
	Table     string                               // "nz_contact" (default)
	Prefix    string                               // "/api/contact" (default)
	Limit     gin.HandlerFunc                      // guardapi.Limit(1, 5) (default), for each visitor
	Check     func(message *Message) error         // own rules, the error is shown to the visitor
	OnMessage func(ctx context.Context, m Message) // send a mail to the owner
	Admin     gin.HandlerFunc                      // perms.Require("contact", "manage"); nil -> no admin routes
	Logger    *slog.Logger                         // slog.Default() (default)
}

// Module [Public]: saves messages of the contact form.
type Module struct {
	config Config
	table  dbtable.Table[Message]
}

// Error [Public]: a message for the user with its HTTP status.
type Error struct {
	Status  int
	Message string
}

// Error [Public]: returns the message.
func (e *Error) Error() string { return e.Message }

// ErrNotFound [Public]: there is no such message.
var ErrNotFound error = &Error{http.StatusNotFound, "message not found"}

// New [Public]: creates the module.
func New(config Config) *Module {
	if config.Dialect == "" {
		config.Dialect = "sqlite"
	}
	if config.Table == "" {
		config.Table = "nz_contact"
	}
	if config.Prefix == "" {
		config.Prefix = "/api/contact"
	}
	if config.Limit == nil {
		config.Limit = guardapi.Limit(1, 5)
	}
	if config.Logger == nil {
		config.Logger = slog.Default()
	}
	return &Module{config, dbtable.Table[Message]{DB: config.DB, Dialect: config.Dialect, Name: config.Table}}
}

// Init [Public]: creates the table and mounts the routes.
func (m *Module) Init() error {
	c := m.config
	if c.DB == nil {
		return errors.New("contact-api: DB is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := m.table.Sync(ctx); err != nil {
		return fmt.Errorf("contact-api: %w", err)
	}
	if c.Router == nil {
		return nil
	}
	c.Router.POST(c.Prefix, c.Limit, m.handleSend)
	if c.Admin != nil {
		admin := c.Router.Group(c.Prefix, c.Admin)
		admin.GET("", m.handleList)
		admin.PUT("/:id", m.handleDone)
		admin.DELETE("/:id", m.handleDelete)
	}
	return nil
}

// Send [Public]: checks and saves a message, and tells the owner.
func (m *Module) Send(ctx context.Context, message Message) (Message, error) {
	if err := errors.Join(clean("name", &message.Name, 100, true), clean("email", &message.Email, 254, false), clean("phone", &message.Phone, 30, false),
		clean("subject", &message.Subject, 200, false), clean("text", &message.Text, 5000, true)); err != nil {
		return message, err
	}
	if message.Email == "" && message.Phone == "" {
		return message, &Error{http.StatusBadRequest, "write your email or phone, so we can answer"}
	}
	if message.Email != "" {
		if address, err := mail.ParseAddress(message.Email); err != nil || address.Address != message.Email {
			return message, &Error{http.StatusBadRequest, "wrong email"}
		}
	}
	// One line: the subject and the name can go into an email header.
	for _, text := range []*string{&message.Name, &message.Subject, &message.Phone} {
		*text = strings.Join(strings.Fields(*text), " ")
	}
	if m.config.Check != nil {
		if err := m.config.Check(&message); err != nil {
			return message, &Error{http.StatusBadRequest, err.Error()}
		}
	}
	message.ID, message.Done, message.CreatedAt = strings.ToLower(rand.Text()), false, time.Now().UnixMilli()
	if err := m.table.Insert(ctx, message); err != nil {
		return message, err
	}
	if m.config.OnMessage != nil {
		m.config.OnMessage(context.WithoutCancel(ctx), message)
	}
	return message, nil
}

// List [Public]: returns messages, open ones first, then the newest; page starts at 1.
func (m *Module) List(ctx context.Context, page int) ([]Message, error) {
	page = min(max(page, 1), 1_000_000)
	return m.table.Find(ctx, "ORDER BY done, created_at DESC, id LIMIT 50 OFFSET ?", (page-1)*50)
}

// Done [Public]: marks a message as answered, or open again.
func (m *Module) Done(ctx context.Context, id string, done bool) error {
	if _, err := m.table.Exec(ctx, "UPDATE {t} SET done = ? WHERE id = ?", done, id); err != nil {
		return err
	}
	found, err := m.table.Find(ctx, "WHERE id = ?", id)
	if err == nil && len(found) == 0 {
		err = ErrNotFound
	}
	return err
}

// Delete [Public]: deletes a message.
func (m *Module) Delete(ctx context.Context, id string) error {
	n, err := m.table.Exec(ctx, "DELETE FROM {t} WHERE id = ?", id)
	if err == nil && n == 0 {
		err = ErrNotFound
	}
	return err
}

// Clean [Public]: deletes messages older than age, call it every day.
func (m *Module) Clean(ctx context.Context, age time.Duration) (int64, error) {
	return m.table.Exec(ctx, "DELETE FROM {t} WHERE created_at < ?", time.Now().Add(-age).UnixMilli())
}

// clean [Private]: removes spaces around the text and letters that databases refuse, and checks its length.
func clean(name string, text *string, size int, required bool) error {
	*text = strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(*text, ""), "\x00", ""))
	if required && *text == "" {
		return &Error{http.StatusBadRequest, name + " is required"}
	}
	if len([]rune(*text)) > size {
		return &Error{http.StatusBadRequest, fmt.Sprintf("%s: %d characters at most", name, size)}
	}
	return nil
}

// answer [Private]: writes the value, or the error.
func (m *Module) answer(c *gin.Context, value any, err error) {
	c.Header("Cache-Control", "no-store")
	var refused *Error
	switch {
	case errors.As(err, &refused):
		c.JSON(refused.Status, gin.H{"error": refused.Message})
	case err != nil:
		m.config.Logger.Error("contact-api: "+c.Request.Method+" "+c.FullPath(), "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "something went wrong, try again"})
	case value == nil:
		c.Status(http.StatusNoContent)
	default:
		c.JSON(http.StatusOK, value)
	}
}

// body [Private]: reads the JSON body, or answers 400.
func body(c *gin.Context, into any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	if err := c.ShouldBindJSON(into); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
		return false
	}
	return true
}

// handleSend [Route]: POST /api/contact
func (m *Module) handleSend(c *gin.Context) {
	var in struct {
		Message
		Website string `json:"website"` // hidden field: only robots fill it in
	}
	if !body(c, &in) {
		return
	}
	if in.Website != "" {
		m.answer(c, gin.H{"ok": true}, nil)
		return
	}
	_, err := m.Send(c.Request.Context(), in.Message)
	m.answer(c, gin.H{"ok": true}, err)
}

// handleList [Route]: GET /api/contact?page=1
func (m *Module) handleList(c *gin.Context) {
	page, _ := strconv.Atoi(c.Query("page"))
	messages, err := m.List(c.Request.Context(), page)
	m.answer(c, messages, err)
}

// handleDone [Route]: PUT /api/contact/:id
func (m *Module) handleDone(c *gin.Context) {
	var in struct{ Done bool }
	if body(c, &in) {
		m.answer(c, nil, m.Done(c.Request.Context(), c.Param("id"), in.Done))
	}
}

// handleDelete [Route]: DELETE /api/contact/:id
func (m *Module) handleDelete(c *gin.Context) {
	m.answer(c, nil, m.Delete(c.Request.Context(), c.Param("id")))
}
