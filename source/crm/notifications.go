package crm

import (
	"bytes"
	"cloud.google.com/go/firestore"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

type Notice struct {
	Calendar *calendarNotice `json:"-"`
	Appointment string    `json:"-"`
	Expires     time.Time `json:"-"`

	Keyboard string `json:"keyboard,omitempty"`

	Fingerprint string    `json:"-"`
	Job         string    `json:"job"`
	Target      string    `json:"target"`
	Text        string    `json:"text"`
	Status      string    `json:"status"`
	Error       string    `json:"error"`
	Attempts    int       `json:"attempts"`
	Created     time.Time `json:"created"`
	Lease       time.Time `json:"lease"`
	Sent        time.Time `json:"sent"`
}

func (s *Server) notifications(w http.ResponseWriter, r *http.Request) {
	ds, e := s.Collection("outbox").OrderBy("Created", firestore.Desc).Limit(100).Documents(r.Context()).GetAll()
	if e != nil {
		fail(w, 503, "Ошибка чтения уведомлений")
		return
	}
	out := []Notice{}
	for _, d := range ds {
		var n Notice
		if d.DataTo(&n) == nil {
			out = append(out, n)
		}
	}
	write(w, 200, out)
}
func telegram(ctx context.Context, chat, text string) error {
	return telegramKeyboard(ctx, chat, text, nil)
}
func telegramKeyboard(ctx context.Context, chat, text string, keyboard [][]string) error {
	token := os.Getenv("CRM_TELEGRAM_BOT_TOKEN")
	if token == "" || chat == "" {
		return errors.New("Не настроен бот или личный Telegram ID")
	}
	// 2000 runes also fit Telegram's limit when every rune uses two UTF-16 units.
	if len([]rune(text)) > 2000 {
		runes := []rune(text)
		if err := telegramKeyboard(ctx, chat, string(runes[:2000]), nil); err != nil {
			return err
		}
		return telegramKeyboard(ctx, chat, string(runes[2000:]), keyboard)
	}
	payload := map[string]any{"chat_id": chat, "text": text, "disable_web_page_preview": true}
	if len(keyboard) > 0 {
		payload["reply_markup"] = map[string]any{"keyboard": keyboard, "resize_keyboard": true}
	}
	b, _ := json.Marshal(payload)
	req, e := http.NewRequestWithContext(ctx, "POST", "https://api.telegram.org/bot"+token+"/sendMessage", bytes.NewReader(b))
	if e != nil {
		return errors.New("Ошибка настройки Telegram")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, e := (&http.Client{Timeout: 12 * time.Second}).Do(req)
	if e != nil {
		return errors.New("Telegram недоступен")
	}
	defer resp.Body.Close()
	var result struct {
		OK bool `json:"ok"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result) != nil || resp.StatusCode != 200 || !result.OK {
		return errors.New("Telegram отклонил сообщение; проверьте ID и запуск бота пользователем")
	}
	return nil
}
func (s *Server) dispatch(w http.ResponseWriter, r *http.Request) {
	sent, failed, e := s.sendPending(r.Context())
	if e != nil {
		fail(w, 503, "Не удалось обработать очередь")
		return
	}
	write(w, 200, map[string]int{"sent": sent, "failed": failed})
}
func (s *Server) sendPending(ctx context.Context) (int, int, error) {
	ds, e := s.Collection("outbox").Where("Status", "==", "pending").Where("Lease", "<=", time.Now()).OrderBy("Lease", firestore.Asc).Limit(50).Documents(ctx).GetAll()
	if e != nil {
		return 0, 0, e
	}
	sent, failed := 0, 0
	for _, d := range ds {
		var n Notice
		claimed := false
		e = s.DB.RunTransaction(ctx, func(ctx context.Context, tx *firestore.Transaction) error {
			claimed = false
			x, e := tx.Get(d.Ref)
			if e != nil {
				return e
			}
			if e = x.DataTo(&n); e != nil {
				return e
			}
			if n.Status != "pending" || n.Lease.After(time.Now()) {
				return nil
			}
			n.Lease = time.Now().Add(2 * time.Minute)
			n.Attempts++
			claimed = true
			return tx.Set(d.Ref, n)
		})
		if e != nil || !claimed {
			continue
		}
		if n.Job != "" && (n.Fingerprint != "" || n.Appointment != "") {
			jobDoc, readErr := s.Collection("jobs").Doc(n.Job).Get(ctx)
			var current Job
			if readErr != nil || jobDoc.DataTo(&current) != nil {
				failed++
				continue
			}
			if noticeObsolete(n, current, time.Now()) {
				n.Status = "superseded"
				_, err := d.Ref.Set(ctx, n)
				if err != nil {
					return sent, failed, err
				}
				continue
			}
		}
		chat := ""
		if n.Calendar == nil && n.Target == "owner" {
			chat = os.Getenv("CRM_OWNER_TELEGRAM_ID")
		} else if n.Calendar == nil {
			ud, err := s.Collection("users").Doc(n.Target).Get(ctx)
			var u User
			if err == nil && ud.DataTo(&u) == nil && u.Active {
				chat = u.TelegramID
			}
		}
		var keyboard [][]string
		if n.Keyboard != "" {
			if json.Unmarshal([]byte(n.Keyboard), &keyboard) != nil {
				return sent, failed, errors.New("Некорректная клавиатура уведомления")
			}
		}
		if n.Calendar != nil {
			e = n.Calendar.send(n.Created)
		} else {
			e = telegramKeyboard(ctx, chat, n.Text, keyboard)
		}
		if e == nil {
			n.Status = "sent"
			n.Sent = time.Now()
			n.Error = ""
			sent++
		} else {
			n.Error = e.Error()
			n.Lease = time.Now().Add(time.Duration(min(n.Attempts, 30)) * time.Minute)
			failed++
		}
		if _, err := d.Ref.Set(ctx, n); err != nil {
			return sent, failed, err
		}
	}
	return sent, failed, nil
}
func (s *Server) tickHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" || !internalAuthorized(r) {
		fail(w, 403, "Нет доступа")
		return
	}
	// The same indexed range covers both reminder windows.
	now := time.Now().UTC()
	ds, e := s.Collection("jobs").Where("Status", "==", "scheduled").Where("Proposal.Start", ">", now).Where("Proposal.Start", "<=", now.Add(24*time.Hour)).Documents(r.Context()).GetAll()
	if e != nil {
		fail(w, 503, "Проверьте индекс Status / Proposal.Start")
		return
	}
	for _, d := range ds {
		var j Job
		if d.DataTo(&j) != nil {
			continue
		}
		for _, target := range []string{"owner", j.Mechanic} {
			if target == "" {
				continue
			}
			expires := j.Proposal.Start.Add(-time.Hour)
			window := "24h"
			heading := "Напоминание: выезд в течение суток"
			if !j.Proposal.Start.After(now.Add(time.Hour)) {
				window = "1h"
				expires = j.Proposal.Start
				heading = "Напоминание: выезд в течение часа"
			}
			id := digest(j.ID + "-" + appointmentFingerprint(j) + "-" + target + "-" + window)
			_, e = s.Collection("outbox").Doc(id).Create(r.Context(), Notice{Job: j.ID, Target: target, Text: appointmentText(j, s.URL, heading), Status: "pending", Created: now, Appointment: appointmentFingerprint(j), Expires: expires})
			if e != nil && status.Code(e) != codes.AlreadyExists {
				fail(w, 503, "Ошибка сохранения напоминания")
				return
			}
		}
	}
	s.dispatch(w, r)
}
func (s *Server) bot(w http.ResponseWriter, r *http.Request) {
	secret := os.Getenv("CRM_TELEGRAM_WEBHOOK_SECRET")
	if r.Method != "POST" || len(secret) < 32 || subtle.ConstantTimeCompare([]byte(secret), []byte(r.Header.Get("X-Telegram-Bot-Api-Secret-Token"))) != 1 {
		fail(w, 403, "Нет доступа")
		return
	}
	var update struct {
		ID      int64 `json:"update_id"`
		Message struct {
			From struct {
				ID int64 `json:"id"`
			} `json:"from"`
			Chat struct {
				ID   int64  `json:"id"`
				Type string `json:"type"`
			} `json:"chat"`
			Text string `json:"text"`
		} `json:"message"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if json.NewDecoder(r.Body).Decode(&update) != nil {
		fail(w, 400, "Invalid update")
		return
	}
	if update.Message.Chat.Type != "private" || update.Message.From.ID != update.Message.Chat.ID || update.ID < 0 {
		write(w, 200, map[string]bool{"ok": true})
		return
	}
	actor := strconv.FormatInt(update.Message.From.ID, 10)
	ds, e := s.Collection("users").Where("TelegramID", "==", actor).Limit(2).Documents(r.Context()).GetAll()
	if e != nil {
		fail(w, 503, "Временно недоступно")
		return
	}
	if len(ds) != 1 {
		write(w, 200, map[string]bool{"ok": true})
		return
	}
	var u User
	if ds[0].DataTo(&u) != nil || !u.Active {
		write(w, 200, map[string]bool{"ok": true})
		return
	}
	if parts := strings.Fields(update.Message.Text); len(parts)==2 && parts[0]=="/approve" && u.Manager() && ledgerKey.MatchString(parts[1]) {
		doc,err:=s.Collection("mechanic_reports").Doc(parts[1]).Get(r.Context())
		var report MechanicReport
		if err!=nil || doc.DataTo(&report)!=nil {fail(w,503,"Отчёт недоступен");return}
		err=s.reviewMechanicReport(r.Context(),u,Job{ID:report.JobID},ReviewReportRequest{ID:report.ID,Decision:"approve"},true)
		if err!=nil {
            if status.Code(err)==codes.Unavailable || status.Code(err)==codes.DeadlineExceeded {fail(w,503,"CRM недоступна");return}
            _=telegram(r.Context(),actor,"Проверка отчёта требует действия в CRM: "+s.URL+"/crm/?job="+report.JobID)
        }
        write(w,200,map[string]bool{"ok":true});return
	}
	if e = s.handleBotReport(r.Context(), u, update.ID, strings.TrimSpace(update.Message.Text)); e != nil {
		fail(w, 503, "Не удалось сохранить ответ; повторите позже")
		return
	}

	s.deliverBotReply(r.Context(), u, update.ID)
	write(w, 200, map[string]bool{"ok": true})
}

func noticeFingerprint(j Job) string {
	b, _ := json.Marshal(struct {
		Status, Mechanic string
		Proposal         Proposal
		Report           Report
	}{j.Status, j.Mechanic, j.Proposal, j.Report})
	return digest(string(b))
}

// Deliberately excludes unrelated edits and job revision: they must not repeat reminders.
func appointmentFingerprint(j Job) string {
	return digest(j.ID + "|" + j.Mechanic + "|" + j.Proposal.Start.UTC().Format(time.RFC3339Nano) + "|" + j.Proposal.End.UTC().Format(time.RFC3339Nano))
}
func noticeObsolete(n Notice, j Job, now time.Time) bool {
	if !n.Expires.IsZero() && !now.Before(n.Expires) {
		return true
	}
	if n.Appointment != "" {
		return j.Status != "scheduled" || !j.Proposal.Start.After(now) || n.Appointment != appointmentFingerprint(j)
	}
	return n.Fingerprint != "" && n.Fingerprint != noticeFingerprint(j)
}
func appointmentText(j Job, base, heading string) string {
	return fmt.Sprintf("%s · %s\n%s — %s (Хельсинки)\nКлиент: %s\nТелефон: %s\nАдрес: %s\nПроблема: %s\nДобавить в календарь телефона (войдите в CRM):\n%s/crm/api/jobs/%s/calendar.ics\nЗаявка: %s/crm/?job=%s\nНапоминания в Telegram: за сутки и за час. Копию в календаре телефона при переносе обновите вручную.", heading, botPlate(j), j.Proposal.Start.In(Helsinki).Format("02.01.2006 15:04"), j.Proposal.End.In(Helsinki).Format("15:04"), j.Name, j.Phone, j.Address, j.Description, base, j.ID, base, j.ID)
}
