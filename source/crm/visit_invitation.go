package crm

import (
	"fmt"
	"strings"
	"time"
)

type calendarNotice struct {
	UID, To, Method string
	Start, End      time.Time
	Sequence        int64
}

func visitInvitation(j Job, method string, revision int64) *calendarNotice {
	return &calendarNotice{UID: digest(j.ID + "/" + j.Mechanic)[:32] + "@liikkuvakorjaamo.fi", To: j.CalendarRecipient, Method: method, Start: j.Proposal.Start, End: j.Proposal.End, Sequence: revision}
}

func (n calendarNotice) ics(from string, created time.Time) string {
	stamp := func(t time.Time) string { return t.UTC().Format("20060102T150405Z") }
	lines := []string{"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//Liikkuva//CRM//FI", "METHOD:" + n.Method, "BEGIN:VEVENT", "UID:" + n.UID, fmt.Sprint("SEQUENCE:", n.Sequence), "DTSTAMP:" + stamp(created), "DTSTART:" + stamp(n.Start), "DTEND:" + stamp(n.End), "SUMMARY:Liikkuva - mechanic visit", "ORGANIZER:mailto:" + from, "ATTENDEE;RSVP=TRUE:mailto:" + n.To, "CLASS:PRIVATE"}
	if n.Method == "CANCEL" {
		lines = append(lines, "STATUS:CANCELLED")
	} else {
		lines = append(lines, "STATUS:CONFIRMED")
		for _, offset := range []string{"-P1D", "-PT1H"} {
			lines = append(lines, "BEGIN:VALARM", "ACTION:DISPLAY", "TRIGGER:"+offset, "DESCRIPTION:Liikkuva - mechanic visit", "END:VALARM")
		}
	}
	return strings.Join(append(lines, "END:VEVENT", "END:VCALENDAR", ""), "\r\n")
}

func (n calendarNotice) send(created time.Time) error {
	from, _, _, _, err := mailConfig()
	if err != nil {
		return err
	}
	subject := "Подтверждён выезд механика"
	if n.Method == "CANCEL" {
		subject = "Прежнее время выезда отменено"
	}
	_, err = smtpSend(Email{Calendar: &n, From: from, To: n.To, Subject: subject, Body: subject + " · " + n.Start.In(Helsinki).Format("02.01.2006 15:04") + " (Хельсинки). Адрес и заказ доступны в CRM.", Created: created, MessageID: fmt.Sprintf("<visit-%d-%s>", n.Sequence, n.UID)})
	return err
}
