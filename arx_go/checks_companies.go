package main

import (
	"context"
	"strconv"
	"strings"

	"arx/internal/db"
	"arx/internal/reports"
)

// companyChecks are the Data Quality → Companies checks.
func (h *Handler) companyChecks() []dataCheck {
	return []dataCheck{
		{"default-contact", "Default contacts that can't be used",
			"Active companies whose default contact is inactive or isn't one of their own. Choose another on the company's page.",
			[]string{"Company", "Contact", "Problem"},
			h.checkDefaultContact},
	}
}

func (h *Handler) checkDefaultContact(ctx context.Context) ([][]checkCell, error) {
	found, err := h.reports().BadDefaultContacts(ctx)
	return db.MapRows(found, func(c reports.BadDefaultContact) []checkCell {
		var problems []string
		if c.Inactive {
			problems = append(problems, "Contact is inactive")
		}
		switch {
		case c.NoCompany:
			problems = append(problems, "Contact belongs to no company")
		case c.NotOwn:
			problems = append(problems, "Contact belongs to another company")
		}
		return []checkCell{{Text: c.Name, URL: "/supplier/" + strconv.Itoa(c.ID)}, {Text: c.ContactName},
			{Text: strings.Join(problems, "; ")}}
	}), err
}
