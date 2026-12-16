package main

import (
	"arx/internal/attachments"
	"arx/internal/auth"
	"arx/internal/contacts"
	"arx/internal/inventory"
	"arx/internal/parts"
	"arx/internal/purchasing"
	"arx/internal/records"
	"arx/internal/reports"
)

func (h *Handler) attachments() *attachments.Service { return attachments.New(handlerDB{h}) }

func (h *Handler) contacts() *contacts.Service { return contacts.New(handlerDB{h}) }

func (h *Handler) inventory() *inventory.Service { return inventory.New(handlerDB{h}) }

func (h *Handler) parts() *parts.Service { return parts.New(handlerDB{h}) }

func (h *Handler) purchasing() *purchasing.Service { return purchasing.New(handlerDB{h}) }

func (h *Handler) records() *records.Service { return records.New(handlerDB{h}) }

func (h *Handler) reports() *reports.Service { return reports.New(handlerDB{h}) }

func (h *Handler) users() *auth.Service { return auth.New(handlerDB{h}) }
