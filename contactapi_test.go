package contactapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	dbconnector "github.com/SORNISITH/db-connector"
	"github.com/gin-gonic/gin"
)

func call(t *testing.T, r http.Handler, user, method, path, body string, status int, into any) string {
	t.Helper()
	q := httptest.NewRequest(method, path, strings.NewReader(body))
	q.Header.Set("X-User", user)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, q)
	if w.Code != status {
		t.Fatalf("%s %s %s: %d, want %d: %s", user, method, path, w.Code, status, w.Body)
	}
	if into != nil {
		if err := json.Unmarshal(w.Body.Bytes(), into); err != nil {
			t.Fatal(err, w.Body)
		}
	}
	return w.Body.String()
}

func onlyBoss(c *gin.Context) {
	if c.GetHeader("X-User") != "boss" {
		c.AbortWithStatus(http.StatusForbidden)
	}
}

func TestContact(t *testing.T) {
	gin.SetMode(gin.TestMode)
	eachDatabase(t, func(t *testing.T, db *sql.DB, dialect, table string) {
		r := gin.New()
		var told []Message
		m := New(Config{Router: r, DB: db, Dialect: dialect, Table: table, Admin: onlyBoss, OnMessage: func(_ context.Context, m Message) { told = append(told, m) }, Limit: func(*gin.Context) {}})
		if err := m.Init(); err != nil {
			t.Fatal(err)
		}
		const path = "/api/contact"
		for _, wrong := range []string{`{`, `{"name":"Ann","text":"hi"}`, `{"name":"Ann","email":"Ann <a@example.com>","text":"hi"}`, `{"email":"a@example.com","text":"hi"}`} {
			call(t, r, "", "POST", path, wrong, 400, nil)
		}
		call(t, r, "", "POST", path, `{"name":"Bot","email":"a@example.com","text":"buy","website":"http://x"}`, 200, nil)
		if len(told) != 0 {
			t.Fatal("a robot came through")
		}
		call(t, r, "", "POST", path, `{"name":"Ann","email":"a@example.com","subject":"Hi\r\nBcc: b@example.com","text":"ជំរាបសួរ\nline 2","done":true,"id":"x"}`, 200, nil)
		if len(told) != 1 || strings.ContainsAny(told[0].Subject, "\r\n") || told[0].ID == "x" || told[0].Done {
			t.Fatalf("%+v", told)
		}
		call(t, r, "", "GET", path, "", 403, nil)
		var all []Message
		call(t, r, "boss", "GET", path, "", 200, &all)
		if len(all) != 1 || all[0].Text != "ជំរាបសួរ\nline 2" {
			t.Fatal(all)
		}
		call(t, r, "boss", "PUT", path+"/"+all[0].ID, `{"done":true}`, 204, nil)
		call(t, r, "boss", "PUT", path+"/none", `{"done":true}`, 404, nil)
		if n, err := m.Clean(t.Context(), time.Hour); n != 0 || err != nil {
			t.Error("a new message is deleted", err)
		}
		call(t, r, "boss", "DELETE", path+"/"+all[0].ID, "", 204, nil)
		call(t, r, "boss", "DELETE", path+"/"+all[0].ID, "", 404, nil)
	})
}

func TestLimit(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *sql.DB, dialect, table string) {
		r := gin.New()
		if err := New(Config{Router: r, DB: db, Dialect: dialect, Table: table}).Init(); err != nil {
			t.Fatal(err)
		}
		for range 5 {
			call(t, r, "", "POST", "/api/contact", `{}`, 400, nil)
		}
		call(t, r, "", "POST", "/api/contact", `{}`, 429, nil)
		call(t, r, "boss", "GET", "/api/contact", "", 404, nil)
	})
}

func eachDatabase(t *testing.T, test func(t *testing.T, db *sql.DB, dialect, table string)) {
	for name, dsn := range map[string]string{
		"sqlite":   filepath.Join(t.TempDir(), "test.db"),
		"postgres": env("DB_TEST_POSTGRES_DSN", "postgres://nzshare:nzshare@127.0.0.1:5432/nzshare?sslmode=disable"),
		"mysql":    env("DB_TEST_MYSQL_DSN", "nzshare:nzshare@tcp(127.0.0.1:3306)/nzshare?parseTime=true"),
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			db, err := dbconnector.Open(ctx, dbconnector.Config{Dialect: dbconnector.Dialect(name), DSN: dsn})
			if err != nil {
				if name == "sqlite" {
					t.Fatal(err)
				}
				t.Skip("no server: ", err)
			}
			table := fmt.Sprintf("nz_test_%d", time.Now().UnixNano()%1e10)
			t.Cleanup(func() {
				if _, err := db.DB.Exec("DROP TABLE IF EXISTS " + table); err != nil {
					t.Error(err)
				}
				db.Close()
			})
			test(t, db.DB, name, table)
		})
	}
}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
