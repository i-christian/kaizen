package mailer

import (
	"bytes"
	"context"
	"embed"
	ht "html/template"
	tt "text/template"
	"time"

	"github.com/mailtrap/mailtrap-go"
)

//go:embed templates/*
var templateFS embed.FS

type Mailer struct {
	client      *mailtrap.Client
	senderEmail string
	senderName  string
}

func New(sandboxID int64, isSandbox bool, mailtrapAPIToken, senderName, senderEmail string) (*Mailer, error) {
	client, err := mailtrap.NewClient(
		mailtrapAPIToken,
		mailtrap.WithSandbox(isSandbox),
		mailtrap.WithSandboxID(sandboxID),
	)
	if err != nil {
		return nil, err
	}
	return &Mailer{
		client:      client,
		senderEmail: senderEmail,
		senderName:  senderName,
	}, nil
}

func (m *Mailer) Send(recipient, templatFile string, data any) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	textTmpl, err := tt.New("").ParseFS(templateFS, "templates/"+templatFile)
	if err != nil {
		return err
	}

	subject := new(bytes.Buffer)
	err = textTmpl.ExecuteTemplate(subject, "subject", data)
	if err != nil {
		return err
	}

	plainBody := new(bytes.Buffer)
	err = textTmpl.ExecuteTemplate(plainBody, "plainBody", data)
	if err != nil {
		return err
	}

	htmlTmpl, err := ht.New("").ParseFS(templateFS, "templates/"+templatFile)
	if err != nil {
		return err
	}

	htmlBody := new(bytes.Buffer)
	err = htmlTmpl.ExecuteTemplate(htmlBody, "htmlBody", data)
	if err != nil {
		return err
	}

	msg := &mailtrap.SendRequest{
		From:    mailtrap.Address{Email: m.senderEmail, Name: m.senderEmail},
		To:      []mailtrap.Address{{Email: recipient}},
		Subject: subject.String(),
		Text:    plainBody.String(),
		HTML:    htmlBody.String(),
	}

	for i := 1; i <= 3; i++ {
		_, _, err = m.client.Send(ctx, msg)
		if err == nil {
			return nil
		}

		if i != 3 {
			time.Sleep(500 * time.Millisecond)
		}
	}

	return err
}
