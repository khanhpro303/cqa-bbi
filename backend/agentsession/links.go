package agentsession

import (
	"log"
	"sync"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// LinkCase is the link kind of a customer_cases row: a complaint or an
// internal work item.
const LinkCase = "case"

// RowLinker reads the work a created row belongs to. It gets what gorm
// created (a pointer to a row or to a slice of rows) and returns the links,
// or nothing for rows it does not know.
type RowLinker func(created any) []LinkRef

// LinkRef names work a run touched.
type LinkRef struct {
	Kind  string
	RefID string
}

var (
	linkersMu sync.RWMutex
	linkers   = map[string]RowLinker{}
)

// RegisterRowLinker links runs to the work behind rows of table: any row
// created under a run's context (WithRun) links that run. Work that keeps
// its history in a table registers once; no tool needs to report it.
func RegisterRowLinker(table string, linker RowLinker) {
	linkersMu.Lock()
	defer linkersMu.Unlock()
	if linker == nil {
		delete(linkers, table)
		return
	}
	linkers[table] = linker
}

func init() {
	// Complaints and internal work write one event per report, follow-up
	// or update, whichever tool made it.
	RegisterRowLinker((models.CustomerCaseEvent{}).TableName(), func(created any) []LinkRef {
		var refs []LinkRef
		add := func(e models.CustomerCaseEvent) {
			if e.CaseID != "" {
				refs = append(refs, LinkRef{Kind: LinkCase, RefID: e.CaseID})
			}
		}
		switch rows := created.(type) {
		case *models.CustomerCaseEvent:
			add(*rows)
		case *[]models.CustomerCaseEvent:
			for _, e := range *rows {
				add(e)
			}
		case []models.CustomerCaseEvent:
			for _, e := range rows {
				add(e)
			}
		}
		return refs
	})
}

// InstallLinks makes db link runs to the rows created under them.
func InstallLinks(db *gorm.DB) {
	if db == nil {
		return
	}
	err := db.Callback().Create().After("gorm:create").Register("agentsession:link", func(tx *gorm.DB) {
		defer func() {
			if p := recover(); p != nil {
				log.Printf("[agentsession] link callback: %v", p)
			}
		}()
		if tx.Error != nil || tx.Statement == nil || tx.Statement.RowsAffected == 0 {
			return
		}
		run := FromContext(tx.Statement.Context)
		if run == nil {
			return
		}
		linkersMu.RLock()
		linker := linkers[tx.Statement.Table]
		linkersMu.RUnlock()
		if linker == nil {
			return
		}
		for _, ref := range linker(tx.Statement.Dest) {
			run.Link(ref.Kind, ref.RefID)
		}
	})
	if err != nil {
		log.Printf("[agentsession] install link callback: %v", err)
	}
}
