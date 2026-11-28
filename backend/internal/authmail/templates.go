package authmail

import (
	"bytes"
	"errors"
	"html/template"
	"strings"
)

// content é o texto de um e-mail; Link vazio = sem botão (avisos e códigos).
type content struct {
	Subject  string
	Preview  string
	Greeting string
	Lines    []string
	Button   string
	Link     string
	Code     string
	Footer   string
}

var ErrUnsupported = errors.New("unsupported email action")

func firstName(metadata map[string]any) string {
	name, _ := metadata["name"].(string)
	fields := strings.Fields(name)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

func greeting(metadata map[string]any) string {
	if name := firstName(metadata); name != "" {
		return "Olá, " + name + "!"
	}
	return "Olá!"
}

const notYou = "Se não foi você, pode ignorar este e-mail: nada muda na sua conta."
const securityFooter = "Se não foi você, entre agora em “Esqueci minha senha” para criar uma nova senha e fale com a administração do Ganiza."

// Messages monta os e-mails para o evento do Supabase.
func (h *Hook) Messages(p Payload) ([]Message, error) {
	d, u := p.EmailData, p.User
	hello := greeting(u.UserMetadata)
	link := func(tokenHash string) string {
		return h.verifyLink(tokenHash, d.EmailActionType, d.RedirectTo, d.SiteURL)
	}
	single := func(to string, c content) ([]Message, error) {
		message, err := render(to, c)
		return []Message{message}, err
	}
	switch d.EmailActionType {
	case "signup":
		return single(u.Email, content{Subject: "Confirme seu e-mail no Ganiza", Preview: "Falta só um passo para começar.",
			Greeting: hello, Lines: []string{"Que bom ter você no Ganiza! Falta só confirmar seu e-mail para entrar e deixar sua agenda pronta."},
			Button: "Confirmar meu e-mail", Link: link(d.TokenHash), Footer: notYou})
	case "invite":
		return single(u.Email, content{Subject: "Seu acesso ao Ganiza está pronto", Preview: "Crie sua senha e entre.",
			Greeting: hello, Lines: []string{"Você recebeu um convite para usar o Ganiza, o organizador de agendas.", "Toque no botão para criar sua senha e entrar."},
			Button: "Criar minha senha", Link: link(d.TokenHash), Footer: "O link vale por pouco tempo. Se expirar, peça um novo em “Esqueci minha senha”."})
	case "recovery":
		return single(u.Email, content{Subject: "Crie uma nova senha no Ganiza", Preview: "Link para trocar sua senha.",
			Greeting: hello, Lines: []string{"Recebemos um pedido para criar uma nova senha para a sua conta."},
			Button: "Criar nova senha", Link: link(d.TokenHash), Footer: notYou + " O link vale por pouco tempo e só pode ser usado uma vez."})
	case "magiclink":
		return single(u.Email, content{Subject: "Seu link de acesso ao Ganiza", Preview: "Entre com um toque.",
			Greeting: hello, Lines: []string{"Use o botão abaixo para entrar no Ganiza."}, Button: "Entrar no Ganiza", Link: link(d.TokenHash), Footer: notYou})
	case "email", "reauthentication":
		return single(u.Email, content{Subject: "Seu código do Ganiza: " + d.Token, Preview: "Código de confirmação.",
			Greeting: hello, Lines: []string{"Use este código para confirmar:"}, Code: d.Token, Footer: notYou})
	case "email_change":
		next := u.NewEmail
		if next == "" {
			return nil, ErrUnsupported
		}
		toNew := content{Subject: "Confirme seu novo e-mail no Ganiza", Preview: "Confirme a troca de e-mail.", Greeting: hello,
			Lines: []string{"Confirme que este é o novo e-mail da sua conta no Ganiza."}, Button: "Confirmar novo e-mail", Footer: notYou}
		// Os nomes dos campos de hash são invertidos no Supabase (compatibilidade):
		// endereço atual → token_hash_new; endereço novo → token_hash.
		if d.TokenHashNew == "" {
			toNew.Link = link(d.TokenHash)
			return single(next, toNew)
		}
		toNew.Link = link(d.TokenHash)
		current := content{Subject: "Confirme a troca do seu e-mail no Ganiza", Preview: "Pedido de troca de e-mail.", Greeting: hello,
			Lines: []string{"Recebemos um pedido para trocar o e-mail da sua conta para " + next + "."}, Button: "Confirmar a troca",
			Link: link(d.TokenHashNew), Footer: securityFooter}
		first, err := render(u.Email, current)
		if err != nil {
			return nil, err
		}
		second, err := render(next, toNew)
		return []Message{first, second}, err
	case "password_changed_notification":
		return single(u.Email, content{Subject: "Sua senha do Ganiza foi alterada", Preview: "Aviso de segurança.", Greeting: hello,
			Lines: []string{"A senha da sua conta no Ganiza acabou de ser alterada."}, Footer: securityFooter})
	case "email_changed_notification":
		to := d.OldEmail
		if to == "" {
			to = u.Email
		}
		return single(to, content{Subject: "O e-mail da sua conta no Ganiza mudou", Preview: "Aviso de segurança.", Greeting: hello,
			Lines: []string{"O e-mail da sua conta no Ganiza foi trocado para " + u.Email + "."}, Footer: securityFooter})
	case "phone_changed_notification", "identity_linked_notification", "identity_unlinked_notification",
		"mfa_factor_enrolled_notification", "mfa_factor_unenrolled_notification":
		return single(u.Email, content{Subject: "Aviso de segurança da sua conta no Ganiza", Preview: "Houve uma mudança na sua conta.", Greeting: hello,
			Lines: []string{"Houve uma mudança nas configurações de acesso da sua conta no Ganiza."}, Footer: securityFooter})
	}
	return nil, ErrUnsupported
}

var page = template.Must(template.New("mail").Parse(`<!doctype html>
<html lang="pt-BR"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>{{.Subject}}</title></head>
<body style="margin:0;padding:0;background:#f4f6fb;font-family:-apple-system,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;color:#101828;">
<span style="display:none;max-height:0;overflow:hidden;">{{.Preview}}</span>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background:#f4f6fb;padding:32px 16px;"><tr><td align="center">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:520px;background:#ffffff;border-radius:14px;border:1px solid #e4e7ec;">
<tr><td style="padding:28px 32px 8px;"><span style="display:inline-block;width:30px;height:30px;border-radius:8px;background:#2152e5;vertical-align:middle;"></span>
<span style="font-size:19px;font-weight:700;letter-spacing:-0.3px;vertical-align:middle;margin-left:8px;">Ganiza<span style="color:#2152e5;">.</span></span></td></tr>
<tr><td style="padding:16px 32px 8px;"><p style="margin:0 0 14px;font-size:17px;font-weight:600;">{{.Greeting}}</p>
{{range .Lines}}<p style="margin:0 0 12px;font-size:15px;line-height:1.55;color:#344054;">{{.}}</p>{{end}}
{{if .Code}}<p style="margin:18px 0;font-size:30px;font-weight:700;letter-spacing:6px;color:#101828;">{{.Code}}</p>{{end}}
{{if .Link}}<p style="margin:22px 0;"><a href="{{.Link}}" style="display:inline-block;background:#2152e5;color:#ffffff;text-decoration:none;font-weight:600;font-size:15px;padding:12px 22px;border-radius:8px;">{{.Button}}</a></p>
<p style="margin:0 0 12px;font-size:12px;line-height:1.5;color:#667085;">Se o botão não funcionar, copie e cole este endereço no navegador:<br><a href="{{.Link}}" style="color:#2152e5;word-break:break-all;">{{.Link}}</a></p>{{end}}
</td></tr>
<tr><td style="padding:8px 32px 28px;"><p style="margin:12px 0 0;padding-top:14px;border-top:1px solid #eaecf0;font-size:12px;line-height:1.5;color:#667085;">{{.Footer}}</p></td></tr>
</table>
<p style="margin:16px 0 0;font-size:11px;color:#98a2b3;">Ganiza · Organizador de agendas</p>
</td></tr></table></body></html>`))

func render(to string, c content) (Message, error) {
	if strings.TrimSpace(to) == "" {
		return Message{}, ErrUnsupported
	}
	var html bytes.Buffer
	if err := page.Execute(&html, c); err != nil {
		return Message{}, err
	}
	var text strings.Builder
	text.WriteString(c.Greeting + "\n\n")
	for _, line := range c.Lines {
		text.WriteString(line + "\n\n")
	}
	if c.Code != "" {
		text.WriteString(c.Code + "\n\n")
	}
	if c.Link != "" {
		text.WriteString(c.Button + ": " + c.Link + "\n\n")
	}
	text.WriteString(c.Footer + "\n\n— Ganiza · Organizador de agendas\n")
	return Message{To: to, Subject: c.Subject, HTML: html.String(), Text: text.String()}, nil
}
