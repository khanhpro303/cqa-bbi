package handlers

import (
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/sepay"
	"gorm.io/gorm"
)

type sepayCashflowTotals struct {
	MoneyIn          int64 `json:"money_in"`
	MoneyOut         int64 `json:"money_out"`
	TransactionCount int64 `json:"transaction_count"`
}

type sepayCashflowDay struct {
	Date    string `json:"date"`
	EndDate string `json:"end_date,omitempty"`
	sepayCashflowTotals
}

type sepayCashflowBank struct {
	Gateway string `json:"gateway"`
	sepayCashflowTotals
}

type sepayCashflowDashboard struct {
	Connected bool                `json:"connected"`
	Totals    sepayCashflowTotals `json:"totals"`
	Daily     []sepayCashflowDay  `json:"daily"`
	Banks     []sepayCashflowBank `json:"banks"`
}

type sepayCashflowAggregate struct {
	BucketIndex      int    `gorm:"column:bucket_index"`
	Gateway          string `gorm:"column:gateway"`
	MoneyIn          int64  `gorm:"column:money_in"`
	MoneyOut         int64  `gorm:"column:money_out"`
	TransactionCount int64  `gorm:"column:transaction_count"`
}

type sepayCashflowBucket struct {
	Start   time.Time
	End     time.Time
	Date    string
	EndDate string
}

func sepayCashflowBuckets(from, to time.Time, loc *time.Location) []sepayCashflowBucket {
	fromLocal, toLocal := from.In(loc), to.In(loc)
	fromCivil := time.Date(fromLocal.Year(), fromLocal.Month(), fromLocal.Day(), 0, 0, 0, 0, time.UTC)
	toCivil := time.Date(toLocal.Year(), toLocal.Month(), toLocal.Day(), 0, 0, 0, 0, time.UTC)
	totalDays := int((toCivil.Unix() - fromCivil.Unix()) / int64((24 * time.Hour).Seconds()))
	if totalDays <= 0 {
		return []sepayCashflowBucket{}
	}
	const maxBuckets = 366
	bucketDays := (totalDays + maxBuckets - 1) / maxBuckets
	bucketCount := (totalDays + bucketDays - 1) / bucketDays
	buckets := make([]sepayCashflowBucket, 0, bucketCount)
	for startDay := 0; startDay < totalDays; startDay += bucketDays {
		endDay := min(startDay+bucketDays, totalDays)
		start := fromLocal.AddDate(0, 0, startDay)
		end := fromLocal.AddDate(0, 0, endDay)
		bucket := sepayCashflowBucket{Start: start.UTC(), End: end.UTC(), Date: start.Format(time.DateOnly)}
		if endDay-startDay > 1 {
			bucket.EndDate = end.AddDate(0, 0, -1).Format(time.DateOnly)
		}
		buckets = append(buckets, bucket)
	}
	return buckets
}

func sepayCashflowData(database *gorm.DB, tenantID string, from, to time.Time, loc *time.Location, now time.Time) (sepayCashflowDashboard, error) {
	buckets := sepayCashflowBuckets(from, to, loc)

	result := sepayCashflowDashboard{
		Daily: make([]sepayCashflowDay, len(buckets)),
		Banks: []sepayCashflowBank{},
	}
	for index, bucket := range buckets {
		result.Daily[index].Date = bucket.Date
		result.Daily[index].EndDate = bucket.EndDate
	}

	through := to
	if now.Before(through) {
		through = now
	}
	if !from.Before(through) {
		return result, nil
	}

	var aggregates []sepayCashflowAggregate
	var bucketCase strings.Builder
	bucketCase.WriteString("CASE")
	bucketArgs := make([]any, 0, len(buckets)*2)
	for index, bucket := range buckets {
		if !bucket.Start.Before(through) {
			break
		}
		cutoff := bucket.End
		if through.Before(cutoff) {
			cutoff = through
		}
		bucketCase.WriteString(" WHEN transaction_date < ? THEN ?")
		bucketArgs = append(bucketArgs, cutoff, index)
		if cutoff.Equal(through) {
			break
		}
	}
	bucketCase.WriteString(" END")
	selectAggregate := bucketCase.String() + " AS bucket_index, gateway, " +
		"COALESCE(SUM(CASE WHEN transfer_type = 'in' THEN transfer_amount ELSE 0 END), 0) AS money_in, " +
		"COALESCE(SUM(CASE WHEN transfer_type = 'out' THEN transfer_amount ELSE 0 END), 0) AS money_out, " +
		"COUNT(*) AS transaction_count"
	if err := database.Model(&models.SePayTransaction{}).
		Where("tenant_id = ? AND transaction_date >= ? AND transaction_date < ?", tenantID, from, through).
		Select(selectAggregate, bucketArgs...).Group("bucket_index, gateway").Order("bucket_index ASC, gateway ASC").Scan(&aggregates).Error; err != nil {
		return result, err
	}
	bankIndexes := make(map[string]int)
	for _, aggregate := range aggregates {
		if aggregate.BucketIndex >= 0 && aggregate.BucketIndex < len(result.Daily) {
			result.Daily[aggregate.BucketIndex].MoneyIn += aggregate.MoneyIn
			result.Daily[aggregate.BucketIndex].MoneyOut += aggregate.MoneyOut
			result.Daily[aggregate.BucketIndex].TransactionCount += aggregate.TransactionCount
		}
		bankIndex, ok := bankIndexes[aggregate.Gateway]
		if !ok {
			bankIndex = len(result.Banks)
			bankIndexes[aggregate.Gateway] = bankIndex
			result.Banks = append(result.Banks, sepayCashflowBank{Gateway: aggregate.Gateway})
		}
		result.Banks[bankIndex].MoneyIn += aggregate.MoneyIn
		result.Banks[bankIndex].MoneyOut += aggregate.MoneyOut
		result.Banks[bankIndex].TransactionCount += aggregate.TransactionCount
		result.Totals.MoneyIn += aggregate.MoneyIn
		result.Totals.MoneyOut += aggregate.MoneyOut
		result.Totals.TransactionCount += aggregate.TransactionCount
	}
	sort.Slice(result.Banks, func(left, right int) bool {
		if result.Banks[left].MoneyIn == result.Banks[right].MoneyIn {
			return result.Banks[left].Gateway < result.Banks[right].Gateway
		}
		return result.Banks[left].MoneyIn > result.Banks[right].MoneyIn
	})
	return result, nil
}

// GetSePayDashboard returns the tenant's recent SePay cash flow for the home dashboard.
// GET /tenants/:tenantId/dashboard/sepay?from=YYYY-MM-DD&to=YYYY-MM-DD
func GetSePayDashboard(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := middleware.GetTenantID(c)
		loc := dashboardLocation(db.DB, tenantID)
		now := time.Now()
		from, to, err := dashboardDateRange(now, c.Query("from"), c.Query("to"), loc)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_date_range"})
			return
		}
		status, err := sepay.LoadStatus(c.Request.Context(), db.DB, tenantID, cfg.EncryptionKey)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Không đọc được kết nối SePay."})
			return
		}
		response, err := sepayCashflowData(db.DB.WithContext(c.Request.Context()), tenantID, from, to, loc, now)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Không đọc được dòng tiền SePay."})
			return
		}
		response.Connected = status.HasSecret
		c.JSON(http.StatusOK, response)
	}
}
