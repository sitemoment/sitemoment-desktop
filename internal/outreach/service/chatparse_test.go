// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"slices"
	"testing"
	"time"
)

func local(t time.Time) string { return t.Local().Format("2006-01-02 15:04") }

func TestWhatsAppLines(t *testing.T) {
	ios := "\u200e[06/03/2023, 21:45:12] Maya Chen: \u200eMessages and calls are end-to-end encrypted.\n[06/03/2023, 21:45:12] Maya Chen: Hi! Saw your talk\n[13/03/2023, 09:01:02] Alex Rivera: Thanks Maya,\nhappy to chat next week\n"
	export, err := ParseWhatsApp(ios, "Maya Chen", "")
	if err != nil {
		t.Fatal(err)
	}
	if export.Order != "dmy" || !export.OrderCertain || len(export.Messages) != 2 {
		t.Fatalf("%+v", export)
	}
	if export.Messages[1].Text != "Thanks Maya,\nhappy to chat next week" || export.Messages[1].Author != "Alex Rivera" {
		t.Errorf("message %+v", export.Messages[1])
	}
	if !slices.Equal(export.Authors, []AuthorCount{{"Alex Rivera", 1}, {"Maya Chen", 1}}) {
		t.Errorf("authors %+v", export.Authors)
	}

	android := "3/14/23, 9:05 PM - Messages and calls are end-to-end encrypted.\n3/14/23, 9:05 PM - +1 555-0100: hello\n3/14/23, 12:10 AM - Me Myself: <Media omitted>\n"
	export, err = ParseWhatsApp(android, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if export.Order != "mdy" || len(export.Messages) != 2 {
		t.Fatalf("%+v", export)
	}
	if local(export.Messages[0].At) != "2023-03-14 21:05" || export.Messages[1].At.Local().Format("15:04") != "00:10" {
		t.Errorf("times %v %v", export.Messages[0].At.Local(), export.Messages[1].At.Local())
	}
	if PhoneDigits(export.Messages[0].Author) != "15550100" {
		t.Errorf("phone %q", PhoneDigits(export.Messages[0].Author))
	}
}

func TestWhatsAppDateOrderAndCJK(t *testing.T) {
	text := "01/02/2024, 10:00 - A: one\n03/04/2024, 11:00 - B: two\n"
	export, _ := ParseWhatsApp(text, "", "")
	if export.Order != "dmy" || export.OrderCertain {
		t.Errorf("ambiguous: %s %v", export.Order, export.OrderCertain)
	}
	mdy, _ := ParseWhatsApp(text, "", "mdy")
	if mdy.Messages[0].At.Local().Format("2006-01-02") != "2024-01-02" {
		t.Errorf("mdy %v", mdy.Messages[0].At.Local())
	}
	zh, err := ParseWhatsApp("2024/5/4 下午3:12 - 张三: 你好\n2024/5/4 上午12:05 - 我: 在吗\n", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if zh.Order != "ymd" || local(zh.Messages[0].At) != "2024-05-04 15:12" || zh.Messages[1].At.Local().Format("15:04") != "00:05" {
		t.Errorf("zh %s %v %v", zh.Order, zh.Messages[0].At.Local(), zh.Messages[1].At.Local())
	}
	if de, err := ParseWhatsApp("[24.12.23, 18:30:05] Lena: Frohe Weihnachten\n", "", ""); err != nil || len(de.Messages) != 1 {
		t.Errorf("de %+v %v", de, err)
	}
	if _, err := ParseWhatsApp("just some text\n", "", ""); err == nil {
		t.Error("plain text parsed")
	}
	if _, err := ParseWhatsApp("13/02/2024, 10:00 - A: one\n", "", "mdy"); err == nil {
		t.Error("a date that doesn't fit the chosen order parsed")
	}
}

func TestWhatsAppTitleAndKeys(t *testing.T) {
	if WhatsAppTitle("WhatsApp Chat with Maya Chen.txt") != "Maya Chen" || WhatsAppTitle("WhatsApp Chat - +1 555 0100.zip") != "+1 555 0100" || WhatsAppTitle("_chat.txt") != "" {
		t.Error("WhatsAppTitle")
	}
	if WhatsAppKey("+1 (555) 0100") != WhatsAppKey("15550100") || WhatsAppKey("Maya Chen") != WhatsAppKey("maya chen ") {
		t.Error("WhatsAppKey")
	}
	m := ChatMessage{At: time.Now(), Author: "A", Text: "x"}
	if again := (ChatMessage{At: m.At, Author: "A", Text: "x"}); m.Key() != again.Key() || len(m.Key()) != 12 {
		t.Error("Key")
	}
}

func TestLinkedIn(t *testing.T) {
	messages := "CONVERSATION ID,CONVERSATION TITLE,FROM,SENDER PROFILE URL,TO,RECIPIENT PROFILE URLS,DATE,SUBJECT,CONTENT,FOLDER\n" +
		"c1,,Alex Rivera,https://www.linkedin.com/in/alex-rivera,Maya Chen,https://www.linkedin.com/in/maya-chen/,2024-03-05 18:22:10 UTC,,\"Hi Maya, loved the paper\",INBOX\n" +
		"c1,,Maya Chen,https://www.linkedin.com/in/maya-chen,Alex Rivera,https://www.linkedin.com/in/alex-rivera,2024-03-06 08:00:00 UTC,,Thanks!,INBOX\n" +
		"c2,,Alex Rivera,https://www.linkedin.com/in/alex-rivera,Sam Ortiz,https://www.linkedin.com/in/sam-ortiz,2024-04-01 10:00:00 UTC,Intro,Hello Sam,INBOX\n" +
		"c3,,Spammer,https://www.linkedin.com/in/spam,Alex Rivera,https://www.linkedin.com/in/alex-rivera,2024-04-02 10:00:00 UTC,,Buy now,SPAM\n"
	connections := "Notes:\n\"When exporting your connection data, you may notice...\"\n\nFirst Name,Last Name,URL,Email Address,Company,Position,Connected On\nMaya,Chen,https://www.linkedin.com/in/maya-chen,maya@example.org,Example Lab,Researcher,05 Mar 2024\n"
	export, err := ParseLinkedIn(messages, connections, "")
	if err != nil {
		t.Fatal(err)
	}
	if export.Spam != 1 || len(export.Conversations) != 2 {
		t.Fatalf("%+v", export)
	}
	c1 := export.Conversations[0]
	if c1.Key != "c1" || len(c1.Messages) != 2 || len(c1.Participants) != 2 {
		t.Errorf("c1 %+v", c1)
	}
	if export.Me == nil || export.Me.Handle != "linkedin.com/in/alex-rivera" {
		t.Errorf("me %+v", export.Me)
	}
	if maya := export.Connections["linkedin.com/in/maya-chen"]; maya.Email != "maya@example.org" || maya.Affiliation != "Researcher, Example Lab" {
		t.Errorf("maya %+v", maya)
	}
	if export.Conversations[1].Messages[0].Text != "Intro\n\nHello Sam" {
		t.Errorf("c2 %q", export.Conversations[1].Messages[0].Text)
	}

	one := "FROM,SENDER PROFILE URL,TO,RECIPIENT PROFILE URLS,DATE,CONTENT\nAlex Rivera,https://linkedin.com/in/alex-rivera,Maya Chen,https://linkedin.com/in/maya-chen,2024-03-05 18:22:10 UTC,hi\n"
	if export, _ := ParseLinkedIn(one, "", ""); export.Me != nil {
		t.Error("an owner from one conversation")
	}
	if export, _ := ParseLinkedIn(one, "", "First Name,Last Name,Headline\nAlex,Rivera,Builder\n"); export.Me == nil || export.Me.Name != "Alex Rivera" {
		t.Errorf("owner from the profile %+v", export.Me)
	}
	if _, err := ParseLinkedIn("A,B\n1,2\n", "", ""); err == nil {
		t.Error("a CSV without FROM and DATE parsed")
	}
	if NormalizeLinkedIn("https://www.linkedin.com/in/Maya-Chen/?trk=x") != "linkedin.com/in/maya-chen" || NormalizeLinkedIn("linkedin.com/in/maya-chen") != "linkedin.com/in/maya-chen" {
		t.Error("NormalizeLinkedIn")
	}
	if PhoneDigits("Maya Chen") != "" || PhoneDigits("\u202a+44 7700 900123\u202c") != "447700900123" {
		t.Error("PhoneDigits")
	}
}
