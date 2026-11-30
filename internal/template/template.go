package template

import (
	"bytes"
	"embed"
	"fmt"
	"text/template"
	"time"

	"github.com/eraser-privacy/eraser/internal/broker"
	"github.com/eraser-privacy/eraser/internal/config"
)

//go:embed templates/*.tmpl
var embeddedTemplates embed.FS

// EmailData contains all data available to email templates
type EmailData struct {
	// User profile
	FirstName   string
	LastName    string
	FullName    string
	Email       string
	Address     string
	City        string
	State       string
	ZipCode     string
	Country     string
	Phone       string
	DateOfBirth string

	// Broker info
	BrokerName    string
	BrokerEmail   string
	BrokerWebsite string
	BrokerOptOut  string

	// Metadata
	Date     string
	Year     int
	Month    string
	Template string
}

// Email represents a rendered email ready to send
type Email struct {
	Subject string
	Body    string
}

// Engine handles email template rendering
type Engine struct {
	templates map[string]*template.Template
}

// NewEngine creates a new template engine
func NewEngine() (*Engine, error) {
	e := &Engine{
		templates: make(map[string]*template.Template),
	}

	templateNames := []string{"gdpr", "ccpa", "generic"}
	for _, name := range templateNames {
		content, err := embeddedTemplates.ReadFile("templates/" + name + ".tmpl")
		if err != nil {
			return nil, fmt.Errorf("failed to read embedded template %s: %w", name, err)
		}

		tmpl, err := template.New(name).Parse(string(content))
		if err != nil {
			return nil, fmt.Errorf("failed to parse template %s: %w", name, err)
		}

		e.templates[name] = tmpl
	}

	return e, nil
}

// Render generates an email from a template
func (e *Engine) Render(templateName string, profile config.Profile, b broker.Broker) (*Email, error) {
	tmpl, ok := e.templates[templateName]
	if !ok {
		return nil, fmt.Errorf("unknown template: %s", templateName)
	}

	now := time.Now()
	data := EmailData{
		FirstName:     profile.FirstName,
		LastName:      profile.LastName,
		FullName:      profile.FullName(),
		Email:         profile.Email,
		Address:       profile.Address,
		City:          profile.City,
		State:         profile.State,
		ZipCode:       profile.ZipCode,
		Country:       profile.Country,
		Phone:         profile.Phone,
		DateOfBirth:   profile.DateOfBirth,
		BrokerName:    b.Name,
		BrokerEmail:   b.Email,
		BrokerWebsite: b.Website,
		BrokerOptOut:  b.OptOutURL,
		Date:          now.Format("January 2, 2006"),
		Year:          now.Year(),
		Month:         now.Format("January"),
		Template:      templateName,
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("failed to render template: %w", err)
	}

	subject := e.getSubject(templateName, b.Name)

	return &Email{
		Subject: subject,
		Body:    buf.String(),
	}, nil
}

func (e *Engine) getSubject(templateName, brokerName string) string {
	switch templateName {
	case "gdpr":
		return fmt.Sprintf("GDPR Data Erasure Request - Article 17 Right to Erasure")
	case "ccpa":
		return fmt.Sprintf("CCPA Data Deletion Request - Right to Delete Personal Information")
	default:
		return fmt.Sprintf("Personal Data Removal Request")
	}
}

// AvailableTemplates returns the list of available template names
func (e *Engine) AvailableTemplates() []string {
	templates := make([]string, 0, len(e.templates))
	for name := range e.templates {
		templates = append(templates, name)
	}
	return templates
}

// Minimize cuts a profile down to what a broker needs to find and remove the person.
// Marketing and ad-tech firms match on name and email; the state is kept so the request
// can rest on that state's privacy law. People-search and background-check firms also get
// the city, which their records are keyed on. Street address, phone and date of birth go
// to nobody unless full is set, since a request that carries them hands a firm data it may
// not have had.
func Minimize(p config.Profile, b broker.Broker, full bool) config.Profile {
	if full {
		return p
	}
	out := config.Profile{
		FirstName: p.FirstName,
		LastName:  p.LastName,
		Email:     p.Email,
		State:     p.State,
		Country:   p.Country,
	}
	switch b.Category {
	case "people-search", "background-check":
		out.City = p.City
	}
	return out
}
