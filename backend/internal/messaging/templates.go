package messaging

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"
)

type Purpose string

const (
	Campaign Purpose = "campaign"
	Reminder Purpose = "reminder"
)

func validPurpose(value Purpose) bool { return value == Campaign || value == Reminder }

type TemplateBinding struct {
	ProviderID          string   `json:"provider_id"`
	Purpose             Purpose  `json:"purpose"`
	Variables           []string `json:"variables"`
	ReviewedContentHash string   `json:"reviewed_content_hash"`
}

var (
	contentHashPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
	placeholderPattern = regexp.MustCompile(`\{\{([a-z_]+|[1-9][0-9]*)\}\}`)
)

func allowedVariable(purpose Purpose, name string) bool {
	if name == "business_name" {
		return true
	}
	if purpose == Campaign {
		return name == "client_first_name"
	}
	return purpose == Reminder && (name == "appointment_date" || name == "appointment_time")
}

func ContentHash(template ProviderTemplate) string {
	encoded := []byte{}
	add := func(value string) {
		encoded = strconv.AppendQuote(encoded, value)
		encoded = append(encoded, '\n')
	}
	for _, value := range []string{template.Name, template.Language, template.Category, template.ParameterFormat, strconv.Itoa(len(template.Components))} {
		add(value)
	}
	for _, component := range template.Components {
		for _, value := range []string{component.Type, component.Text, component.Format, strconv.Itoa(len(component.Buttons))} {
			add(value)
		}
		for _, button := range component.Buttons {
			add(button.Type)
			add(button.Text)
		}
	}
	hash := sha256.Sum256(encoded)
	return hex.EncodeToString(hash[:])
}

func templateReason(template ProviderTemplate, binding TemplateBinding) string {
	if template.Status != "APPROVED" {
		return "template_not_approved"
	}
	if ContentHash(template) != binding.ReviewedContentHash {
		return "template_content_changed"
	}
	if (binding.Purpose == Campaign && template.Category != "MARKETING") || (binding.Purpose == Reminder && template.Category != "UTILITY") {
		return "template_category_mismatch"
	}
	format := template.ParameterFormat
	if format == "" {
		format = "POSITIONAL"
	}
	if format != "POSITIONAL" && format != "NAMED" {
		return "unsupported_template"
	}
	bodyCount, buttonCount := 0, 0
	var body string
	for _, component := range template.Components {
		switch component.Type {
		case "BODY":
			bodyCount++
			body = component.Text
		case "FOOTER":
			if strings.ContainsAny(component.Text, "{}") {
				return "unsupported_template"
			}
		case "BUTTONS":
			buttonCount++
			if binding.Purpose != Reminder || len(component.Buttons) != 2 ||
				component.Buttons[0].Type != "QUICK_REPLY" || component.Buttons[1].Type != "QUICK_REPLY" ||
				!strings.EqualFold(component.Buttons[0].Text, "Confirmar") || !strings.EqualFold(component.Buttons[1].Text, "Cancelar") {
				return "unsupported_template"
			}
		default:
			return "unsupported_template"
		}
	}
	if bodyCount != 1 || body == "" || (binding.Purpose == Reminder && buttonCount != 1) || (binding.Purpose == Campaign && buttonCount != 0) {
		return "unsupported_template"
	}
	tokens := map[string]bool{}
	for _, match := range placeholderPattern.FindAllStringSubmatch(body, -1) {
		tokens[match[1]] = true
	}
	if strings.ContainsAny(placeholderPattern.ReplaceAllString(body, ""), "{}") || len(tokens) != len(binding.Variables) {
		return "template_variable_mismatch"
	}
	for index, variable := range binding.Variables {
		key := variable
		if format == "POSITIONAL" {
			key = strconv.Itoa(index + 1)
		}
		if !allowedVariable(binding.Purpose, variable) || !tokens[key] {
			return "template_variable_mismatch"
		}
		delete(tokens, key)
	}
	return ""
}
