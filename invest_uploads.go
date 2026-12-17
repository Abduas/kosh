package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Source files from agents: an annual-report PDF or Screener's Excel export,
// kept as evidence beside the figures read from it. get_upload_link gives
// the agent a one-time Kosh URL; the file streams straight into the bucket.
// Kosh never hands out bucket credentials, and the link works once, for an
// hour.

const maxResearchFile = 50 << 20

const maxWorkbook = 20 << 20

var researchFileTypes = map[string]string{
	"application/pdf": ".pdf",
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet": ".xlsx",
	"application/vnd.ms-excel": ".xls",
	"text/csv":                 ".csv",
	"text/html":                ".html",
	"image/png":                ".png",
	"image/jpeg":               ".jpg",
}

type researchUpload struct {
	ID     int64  `json:"id"`
	TaskID *int64 `json:"taskId"`
	Agent  string `json:"agent"`
	About  string `json:"about"`
	Name   string `json:"name"`
	Type   string `json:"type"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	At     string `json:"at"`
}

// newUploadLink makes a one-time upload link for an agent.
func (a *api) newUploadLink(ctx context.Context, c agentCaller, taskID int64, about string) (map[string]any, error) {
	about = strings.TrimSpace(about)
	if len([]rune(about)) < 5 {
		return nil, errTool("Say what the file is in about, like \"TCS annual report 2025-26\"")
	}
	var task any
	if taskID != 0 {
		if _, err := a.heldTask(ctx, c, taskID); err != nil {
			return nil, err
		}
		task = taskID
	}
	var open int
	a.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM invest_uploads WHERE connection_id = ? AND file_key IS NULL AND expires_at > ?`, c.connID, nowUTC()).Scan(&open)
	if open >= 10 {
		return nil, errTool("You have 10 upload links not used yet; use those first, or wait an hour")
	}
	token := randomKey() + randomKey()
	expires := time.Now().UTC().Add(time.Hour).Format(timeLayout)
	var id int64
	if err := a.db.QueryRowContext(ctx, `INSERT INTO invest_uploads (user_id, token_hash, task_id, connection_id, agent, about, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		c.uid, hashToken(token), task, c.connID, truncateRunes(c.name, 60), truncateRunes(about, 200), expires).Scan(&id); err != nil {
		return nil, err
	}
	link := c.base + "/api/invest/uploads/" + token
	out := map[string]any{
		"uploadId": id,
		"url":      link,
		"expires":  expires,
		"how": fmt.Sprintf("PUT the file's bytes to the url with its Content-Type, and its name in ?name=, like: curl -T report.pdf -H 'Content-Type: application/pdf' '%s?name=report.pdf'. "+
			"A form upload (POST, field \"file\") works too. PDF, Excel, CSV, HTML, PNG or JPEG, up to 50 MB; the link works once. Then list uploadId in submit_task's files.", link),
		"screener": "Screener's Export to Excel is read by Kosh itself: the figures you send are compared with the file's Data Sheet.",
	}
	if fileBucket() == nil {
		out["storage"] = "File storage isn't set up on this Kosh: only Screener's Excel export can be sent, and Kosh keeps the figures it reads from it, not the file."
	}
	return out, nil
}

// PUT or POST /api/invest/uploads/{token}: no session; the token is the key.
func (a *api) receiveUpload(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	b := fileBucket()
	var id, uid int64
	var key sql.NullString
	var expires string
	err := a.db.QueryRowContext(ctx, `SELECT id, user_id, file_key, expires_at FROM invest_uploads WHERE token_hash = ?`, hashToken(r.PathValue("token"))).Scan(&id, &uid, &key, &expires)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		writeError(w, http.StatusNotFound, "This upload link isn't valid. Ask Kosh for a new one with get_upload_link.")
		return
	case err != nil:
		serverError(w, err)
		return
	case key.Valid:
		writeError(w, http.StatusGone, "This upload link was used already. Ask for a new one.")
		return
	case expires < nowUTC():
		writeError(w, http.StatusGone, "This upload link has expired. Ask for a new one.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxResearchFile+64<<10)
	var body io.Reader = r.Body
	name := r.URL.Query().Get("name")
	ctype, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if strings.HasPrefix(ctype, "multipart/") {
		mr, err := r.MultipartReader()
		if err != nil {
			writeError(w, http.StatusBadRequest, "Send the file as a form upload, field \"file\"")
			return
		}
		for {
			part, err := mr.NextPart()
			if err != nil {
				writeError(w, http.StatusBadRequest, "No file was sent (field \"file\")")
				return
			}
			if part.FormName() == "file" {
				body, name = part, part.FileName()
				ctype, _, _ = mime.ParseMediaType(part.Header.Get("Content-Type"))
				break
			}
			part.Close()
		}
	}
	if ctype == "" || ctype == "application/octet-stream" {
		ctype = mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))
		ctype, _, _ = mime.ParseMediaType(ctype)
	}
	ext, ok := researchFileTypes[ctype]
	if !ok {
		writeError(w, http.StatusUnsupportedMediaType, "Send a PDF, Excel, CSV, HTML, PNG or JPEG file, with its Content-Type")
		return
	}
	if b == nil && ext != ".xlsx" {
		writeError(w, http.StatusServiceUnavailable, "File storage isn't set up on this Kosh: only Screener's Excel export can be sent (Kosh keeps the figures it reads, not the file)")
		return
	}
	name = strings.TrimSpace(filepath.Base(name))
	if name == "" || name == "." || name == "/" || utf8.RuneCountInString(name) > 120 {
		name = "source" + ext
	}
	// An Excel workbook is read whole (Screener's are small): Kosh reads
	// the figures in a Screener export itself.
	var extracted any
	var readNote string
	if ext == ".xlsx" {
		data, err := io.ReadAll(io.LimitReader(body, maxWorkbook+1))
		if err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				writeError(w, http.StatusRequestEntityTooLarge, "That file is over 50 MB")
				return
			}
			writeError(w, http.StatusBadRequest, "The upload broke off; send it again")
			return
		}
		if len(data) > maxWorkbook {
			writeError(w, http.StatusRequestEntityTooLarge, "An Excel file can be up to 20 MB")
			return
		}
		exp, err := parseScreenerExport(data)
		switch {
		case err != nil && b == nil:
			writeError(w, http.StatusUnprocessableEntity, "Kosh couldn't read this as Screener's export: "+err.Error())
			return
		case exp == nil && b == nil:
			writeError(w, http.StatusUnprocessableEntity, "This isn't Screener's export (it has no Data Sheet), and without file storage Kosh can't keep other files")
			return
		case err != nil:
			readNote = "Kept, but Kosh couldn't read it as Screener's export: " + err.Error()
		case exp != nil:
			raw, _ := json.Marshal(exp)
			extracted = string(raw)
			readNote = fmt.Sprintf("Kosh read %d years from Screener's export of %s (%s to %s).", len(exp.Years), cmpOr(exp.Company, "the company"), exp.Years[0].PeriodEnd, exp.Years[len(exp.Years)-1].PeriodEnd)
		}
		body = bytes.NewReader(data)
	}
	hash := sha256.New()
	counted := &countingReader{r: io.TeeReader(body, hash)}
	fileKey := "" // stays empty when only the figures are kept
	if b == nil {
		io.Copy(io.Discard, counted)
	} else {
		fileKey = "research/" + randomKey() + ext
		if err := b.put(ctx, fileKey, ctype, counted); err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) || counted.n > maxResearchFile {
				writeError(w, http.StatusRequestEntityTooLarge, "That file is over 50 MB")
				return
			}
			serverError(w, err)
			return
		}
	}
	if counted.n == 0 {
		dropKept(fileKey)
		writeError(w, http.StatusBadRequest, "The file was empty")
		return
	}
	sum := hex.EncodeToString(hash.Sum(nil))
	res, err := a.db.ExecContext(ctx, `UPDATE invest_uploads SET file_key = ?, file_name = ?, file_type = ?, file_size = ?, sha256 = ?, uploaded_at = ?, extracted = ?
		WHERE id = ? AND file_key IS NULL`, fileKey, name, ctype, counted.n, sum, nowUTC(), extracted, id)
	if err != nil {
		dropKept(fileKey)
		serverError(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		dropKept(fileKey)
		writeError(w, http.StatusGone, "This upload link was used already. Ask for a new one.")
		return
	}
	out := map[string]any{"uploadId": id, "name": name, "size": counted.n, "sha256": sum,
		"next": "List this uploadId in submit_task's files."}
	if readNote != "" {
		out["read"] = readNote
	}
	writeJSON(w, http.StatusCreated, out)
}

func (a *api) uploadsFor(ctx context.Context, uid int64) ([]researchUpload, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT id, task_id, agent, about, file_name, file_type, file_size, sha256, uploaded_at FROM invest_uploads
		WHERE user_id = ? AND file_key IS NOT NULL ORDER BY id DESC LIMIT 50`, uid)
	list, err := scanAll(rows, err, func(r *sql.Rows) (u researchUpload, err error) {
		err = r.Scan(&u.ID, &u.TaskID, &u.Agent, &u.About, &u.Name, &u.Type, &u.Size, &u.SHA256, &u.At)
		return
	})
	if list == nil {
		list = []researchUpload{}
	}
	return list, err
}

// GET /api/invest/uploads/{id}/file: the owner opens a source file.
func (a *api) openUpload(w http.ResponseWriter, r *http.Request, uid int64) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	var key sql.NullString
	var name, ctype string
	if err := a.db.QueryRowContext(r.Context(), `SELECT file_key, file_name, file_type FROM invest_uploads WHERE id = ? AND user_id = ?`, id, uid).Scan(&key, &name, &ctype); err != nil {
		respondErr(w, err)
		return
	}
	b := fileBucket()
	if key.Valid && key.String == "" {
		writeError(w, http.StatusNotFound, "Kosh kept only the figures it read from this file, not the file")
		return
	}
	if !key.Valid || b == nil {
		writeError(w, http.StatusNotFound, "No file was uploaded")
		return
	}
	body, size, err := b.get(r.Context(), key.String)
	if err != nil {
		serverError(w, err)
		return
	}
	defer body.Close()
	// HTML from the web is served as a download, never run on Kosh's origin.
	disposition := "inline"
	if ctype == "text/html" {
		disposition = "attachment"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Disposition", disposition+`; filename="`+asciiName(name)+`"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	if size > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	}
	io.Copy(w, body)
}

// dropKept removes a stored upload; an empty key was never stored.
func dropKept(key string) {
	if key != "" {
		removeFiles([]string{key})
	}
}
