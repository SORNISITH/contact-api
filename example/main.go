// Demo of contact-api: go run ./example, then open http://127.0.0.1:8102
package main

import (
	"context"
	"database/sql"
	_ "embed"
	"html/template"
	"log"
	"net/http"
	"sync"

	contactapi "github.com/SORNISITH/contact-api"
	themeui "github.com/SORNISITH/theme-ui"
	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

//go:embed index.html
var pageText string

var page = template.Must(template.New("page").Parse(pageText))

// check [Private]: stops the demo on a setup error.
func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func main() {
	db, err := sql.Open("sqlite", ":memory:")
	check(err)
	db.SetMaxOpenConns(1)
	var (
		mu   sync.Mutex
		sent []contactapi.Message
	)
	r := gin.New()
	check(themeui.New(themeui.Config{Router: r, Pick: func(c *gin.Context) themeui.Theme {
		name, _ := c.Cookie("theme")
		theme, _ := themeui.Find(name)
		return theme
	}}).Init())
	r.GET("/", func(c *gin.Context) {
		if name, set := c.GetQuery("theme"); set {
			if theme, ok := themeui.Find(name); ok {
				c.SetCookie("theme", theme.Name, 0, "/", "", false, true)
			} else {
				c.SetCookie("theme", "", -1, "/", "", false, true)
			}
			c.Redirect(http.StatusSeeOther, "/")
			return
		}
		name, _ := c.Cookie("theme")
		theme, _ := themeui.Find(name)
		c.Header("Content-Type", "text/html; charset=utf-8")
		if err := page.Execute(c.Writer, gin.H{"Themes": themeui.Themes, "Theme": theme}); err != nil {
			log.Print(err)
		}
	})
	contact := contactapi.New(contactapi.Config{
		Router: r, DB: db, Dialect: "sqlite", Limit: func(*gin.Context) {}, Admin: func(*gin.Context) {},
		OnMessage: func(_ context.Context, m contactapi.Message) {
			mu.Lock()
			sent = append(sent, m)
			mu.Unlock()
		},
	})
	check(contact.Init())
	_, err = contact.Send(context.Background(), contactapi.Message{Name: "Ann", Email: "ann@example.com", Subject: "Question", Text: "Is this shirt available in blue?"})
	check(err)
	r.GET("/demo/notified", func(c *gin.Context) {
		mu.Lock()
		defer mu.Unlock()
		last := contactapi.Message{}
		if len(sent) > 0 {
			last = sent[len(sent)-1]
		}
		c.JSON(http.StatusOK, gin.H{"count": len(sent), "last": last})
	})
	check(r.Run("127.0.0.1:8102"))
}
