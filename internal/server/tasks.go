package server

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

const taskKeep = 40

type taskView struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Status    string    `json:"status"`
	Detail    string    `json:"detail"`
	Lines     []string  `json:"lines"`
	Error     string    `json:"error,omitempty"`
	Page      string    `json:"page,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type task struct {
	taskView
	key string
}

type taskHub struct {
	mu    sync.Mutex
	tasks []*task
	subs  map[chan []byte]struct{}
}

func newTaskHub() *taskHub {
	return &taskHub{subs: map[chan []byte]struct{}{}}
}

func (h *taskHub) Start(key, title, page string, fn func(func(string)) error) (taskView, error) {
	view, err := h.begin(key, title, page)
	if err != nil {
		return taskView{}, err
	}
	go h.execute(view.ID, fn)
	return view, nil
}

func (h *taskHub) Run(key, title, page string, fn func(func(string)) error) error {
	view, err := h.begin(key, title, page)
	if err != nil {
		return err
	}
	return h.execute(view.ID, fn)
}

func (h *taskHub) begin(key, title, page string) (taskView, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if key != "" {
		for _, item := range h.tasks {
			if item.key == key && item.Status == "running" {
				if key == "backup" {
					return taskView{}, errors.New("备份或恢复任务正在进行中")
				}
				return taskView{}, errors.New("任务已存在")
			}
		}
	}
	now := time.Now()
	item := &task{
		key: key,
		taskView: taskView{
			ID:        newTaskID(),
			Title:     title,
			Status:    "running",
			Detail:    "已开始",
			Lines:     []string{"已开始"},
			Page:      page,
			CreatedAt: now,
			UpdatedAt: now,
		},
	}
	h.tasks = append([]*task{item}, h.tasks...)
	if len(h.tasks) > taskKeep {
		h.tasks = h.tasks[:taskKeep]
	}
	view := item.view()
	h.broadcast(view)
	return view, nil
}

func (h *taskHub) execute(id string, fn func(func(string)) error) (err error) {
	defer func() {
		if rec := recover(); rec != nil {
			err = errors.New("任务中断")
		}
		h.finish(id, err)
	}()
	err = fn(func(line string) { h.report(id, line) })
	return err
}

func (h *taskHub) report(id, line string) {
	line = clipLine(line)
	if line == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	item := h.find(id)
	if item == nil || item.Status != "running" {
		return
	}
	item.Detail = line
	item.Lines = append(item.Lines, line)
	if len(item.Lines) > 30 {
		item.Lines = item.Lines[len(item.Lines)-30:]
	}
	item.UpdatedAt = time.Now()
	h.broadcast(item.view())
}

func (h *taskHub) finish(id string, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	item := h.find(id)
	if item == nil || item.Status != "running" {
		return
	}
	item.UpdatedAt = time.Now()
	if err != nil {
		item.Status = "error"
		item.Error = clipLine(err.Error())
		item.Detail = item.Error
		item.Lines = append(item.Lines, item.Error)
	} else {
		item.Status = "ok"
		if item.Detail == "" || item.Detail == "已开始" {
			item.Detail = "已完成"
			item.Lines = append(item.Lines, "已完成")
		}
	}
	h.broadcast(item.view())
}

func (h *taskHub) List() []taskView {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.listLocked()
}

func (h *taskHub) listLocked() []taskView {
	out := make([]taskView, 0, len(h.tasks))
	for _, item := range h.tasks {
		out = append(out, item.view())
	}
	return out
}

func (h *taskHub) Subscribe() ([]taskView, <-chan []byte, func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ch := make(chan []byte, 32)
	h.subs[ch] = struct{}{}
	return h.listLocked(), ch, func() { h.unsubscribe(ch) }
}

func (h *taskHub) unsubscribe(ch chan []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.subs[ch]; ok {
		delete(h.subs, ch)
		close(ch)
	}
}

func (h *taskHub) broadcast(view taskView) {
	raw, err := json.Marshal(view)
	if err != nil {
		return
	}
	for ch := range h.subs {
		select {
		case ch <- raw:
		default:
		}
	}
}

func (h *taskHub) find(id string) *task {
	for _, item := range h.tasks {
		if item.ID == id {
			return item
		}
	}
	return nil
}

func (item *task) view() taskView {
	lines := append([]string(nil), item.Lines...)
	if lines == nil {
		lines = []string{}
	}
	view := item.taskView
	view.Lines = lines
	return view
}

func clipLine(line string) string {
	line = strings.TrimSpace(line)
	runes := []rune(line)
	if len(runes) > 180 {
		return string(runes[:180]) + "…"
	}
	return line
}

func newTaskID() string {
	buf := make([]byte, 4)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

func (a *API) listTasks(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"tasks": a.tasks.List()})
}

func (a *API) taskEvents(c *gin.Context) {
	snapshot, ch, cancel := a.tasks.Subscribe()
	defer cancel()
	c.Writer.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	if err := writeSSE(c.Writer, "snapshot", snapshot); err != nil {
		return
	}
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-c.Request.Context().Done():
			return
		case raw, ok := <-ch:
			if !ok {
				return
			}
			if err := writeSSERaw(c.Writer, "task", raw); err != nil {
				return
			}
		case <-ping.C:
			if _, err := fmt.Fprintf(c.Writer, ": ping\n\n"); err != nil {
				return
			}
			if f, ok := c.Writer.(http.Flusher); ok {
				f.Flush()
			}
		}
	}
}

func writeSSE(w http.ResponseWriter, event string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return writeSSERaw(w, event, raw)
}

func writeSSERaw(w http.ResponseWriter, event string, raw []byte) error {
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, raw); err != nil {
		return err
	}
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	return nil
}
