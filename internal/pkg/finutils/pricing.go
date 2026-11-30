package finutils

import (
	"strings"
	"time"

	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/stringutil"
	"qlikrasen/internal/pkg/sysconfig"

	"github.com/Rhymond/go-money"
)

type RequestContext struct {
	Level           database.IdentityEducationLevel
	SubjectCategory string
	Description     string
	FileCount       int
	DueDate         time.Time
}

type PricingEngine struct {
	sysCache *sysconfig.Cache
}

func NewEngine(cache *sysconfig.Cache) *PricingEngine {
	return &PricingEngine{
		sysCache: cache,
	}
}

// Calculate estimates request's price based on simple defined rules
func (e *PricingEngine) Calculate(ctx RequestContext) *money.Money {
	settings := e.sysCache.Get()

	basePriceFloat, _ := stringutil.ConvertStringToFloat(settings.AssignmentBasePrice)
	amount := int64(basePriceFloat * 100)

	switch ctx.Level {
	case database.IdentityEducationLevelSecondary:
		amount = (amount * 120) / 100
	case database.IdentityEducationLevelTertiary:
		amount = (amount * 180) / 100
	case database.IdentityEducationLevelGeneral:
		amount = (amount * 110) / 100
	}

	if ctx.SubjectCategory == "programming" || ctx.SubjectCategory == "technical" {
		amount += (amount * 25) / 100
	}

	if ctx.FileCount > 0 {
		amount += int64(ctx.FileCount) * 50000
	}

	words := len(strings.Fields(ctx.Description))
	if words > 200 {
		amount += int64(words-200) * 1000
	}

	hoursUntilDeadline := time.Until(ctx.DueDate).Hours()
	var urgency int64 = 100

	switch {
	case hoursUntilDeadline < 0:
		urgency = 100
	case hoursUntilDeadline <= 12:
		urgency = 250
	case hoursUntilDeadline <= 24:
		urgency = 200
	case hoursUntilDeadline <= 72:
		urgency = 150
	case hoursUntilDeadline <= 168:
		urgency = 110
	}

	amount = (amount * urgency) / 100

	return money.New(amount, settings.Currency)
}
