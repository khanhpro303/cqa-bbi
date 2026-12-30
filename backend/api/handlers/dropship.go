package handlers

import (
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/dropship"
)

func RegisterDropshipRoutes(public, tenant *gin.RouterGroup, encryptionKey string) {
	service := func() *dropship.Service { return dropship.New(db.DB, encryptionKey) }
	public.POST("/dropship/webhook/:connectionID", func(c *gin.Context) {
		body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_input"})
			return
		}
		err = service().Webhook(c.Request.Context(), c.Param("connectionID"), dropship.WebhookRequest{
			ContentType: c.GetHeader("Content-Type"), Authorization: c.GetHeader("Authorization"),
			SharedSecret: c.GetHeader("X-CQA-Webhook-Secret"), Signature: c.GetHeader("X-Goship-Hmac-Sha256"), Body: body,
		})
		dropshipReply(c, gin.H{"success": true}, err)
	})

	// Every tenant may connect a carrier, like KiotViet or SePay; nothing on
	// the server turns shipping on. Shipments have a right of their own.
	shipping := tenant.Group("/dropship")
	read := middleware.RequirePermission(models.PermDropship, "r")
	write := middleware.RequirePermission(models.PermDropship, "w")
	admin := middleware.RequireRole("owner", "admin")
	shipping.GET("/accounting", read, func(c *gin.Context) {
		settings, err := service().AccountingSettings(c.Request.Context(), middleware.GetTenantID(c))
		c.Header("Cache-Control", "no-store")
		result := gin.H{"enabled": settings.Enabled}
		if middleware.IsTenantManager(c) {
			result["branch_field"], result["branch_id"] = settings.BranchField, settings.BranchID
		}
		dropshipReply(c, result, err)
	})
	shipping.PUT("/accounting", admin, func(c *gin.Context) {
		var input dropship.AccountingSettings
		if !bindDropship(c, &input) {
			return
		}
		err := service().SaveAccountingSettings(c.Request.Context(), middleware.GetTenantID(c), input)
		dropshipReply(c, gin.H{"success": true}, err)
	})
	shipping.GET("/catalog", read, func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"sources": dropship.Sources(), "phases": dropship.Phases(),
			"brands": dropship.Brands(), "detail_fields": dropship.DetailFields(),
		})
	})
	shipping.GET("/connections", read, func(c *gin.Context) {
		role := middleware.GetTenantRole(c)
		rows, err := service().Connections(c.Request.Context(), middleware.GetTenantID(c), role == "owner" || role == "admin")
		c.Header("Cache-Control", "no-store")
		dropshipReply(c, gin.H{"connections": rows}, err)
	})
	shipping.PUT("/connections/:provider", admin, func(c *gin.Context) {
		var input dropship.ConnectionInput
		if !bindDropship(c, &input) {
			return
		}
		err := service().SaveConnection(c.Request.Context(), middleware.GetTenantID(c), c.Param("provider"), input)
		dropshipReply(c, gin.H{"success": true}, err)
	})
	shipping.POST("/connections/:provider/actions/:action", admin, func(c *gin.Context) {
		var input dropship.ActionInput
		if !bindDropship(c, &input) {
			return
		}
		input.RequestHost = dropshipRequestHost(c)
		result, err := service().RunConnectionAction(c.Request.Context(), middleware.GetTenantID(c), c.Param("provider"), c.Param("action"), input)
		if err == nil {
			c.Header("Cache-Control", "no-store")
		}
		dropshipReply(c, gin.H{"result": result}, err)
	})
	// Booking steps a source may need before the booking itself: its own
	// address list and a price quote from every carrier (catalog: booking).
	shipping.GET("/locations/:provider", write, func(c *gin.Context) {
		var sandbox *bool
		if value, err := strconv.ParseBool(c.Query("sandbox")); err == nil {
			sandbox = &value
		}
		rows, err := service().Locations(c.Request.Context(), middleware.GetTenantID(c), c.Param("provider"), sandbox, c.Query("parent"))
		if err == nil {
			c.Header("Cache-Control", "private, max-age=3600")
		}
		dropshipReply(c, gin.H{"locations": rows}, err)
	})
	shipping.POST("/quotes/:provider", write, func(c *gin.Context) {
		var input dropship.QuoteInput
		if !bindDropship(c, &input) {
			return
		}
		rows, err := service().Quotes(c.Request.Context(), middleware.GetTenantID(c), c.Param("provider"), input)
		c.Header("Cache-Control", "no-store")
		dropshipReply(c, gin.H{"quotes": rows}, err)
	})
	shipping.GET("/groups", read, func(c *gin.Context) {
		rows, err := service().Groups(c.Request.Context(), middleware.GetTenantID(c))
		dropshipReply(c, gin.H{"groups": rows}, err)
	})
	shipping.GET("/customers", write, func(c *gin.Context) {
		rows, err := service().Customers(c.Request.Context(), middleware.GetTenantID(c), c.Query("q"))
		c.Header("Cache-Control", "no-store")
		dropshipReply(c, gin.H{"customers": rows}, err)
	})
	shipping.GET("/identity-options", write, func(c *gin.Context) {
		rows, err := service().IdentityGroups(c.Request.Context(), middleware.GetTenantID(c))
		dropshipReply(c, gin.H{"groups": rows}, err)
	})
	// The Cloudify order an order code names, so the assignment form can
	// show whose order it is (and fill the customer) before saving.
	shipping.GET("/order-link", write, func(c *gin.Context) {
		link, err := service().OrderLink(c.Request.Context(), middleware.GetTenantID(c), c.Query("code"))
		c.Header("Cache-Control", "no-store")
		dropshipReply(c, gin.H{"order": link}, err)
	})
	shipping.PATCH("/shipments/:id/identity", write, func(c *gin.Context) {
		var input dropship.IdentityInput
		if !bindDropship(c, &input) {
			return
		}
		row, err := service().AssignIdentity(c.Request.Context(), middleware.GetTenantID(c), middleware.GetUserID(c), c.Param("id"), input)
		dropshipIdentityReply(c, service(), row, err)
	})
	// Corrects an imported parcel assigned to the wrong customer, group or
	// order, while no money has moved for it (dropship.Replaceable).
	shipping.PUT("/shipments/:id/identity", write, func(c *gin.Context) {
		var input dropship.IdentityInput
		if !bindDropship(c, &input) {
			return
		}
		row, err := service().ReplaceIdentity(c.Request.Context(), middleware.GetTenantID(c), middleware.GetUserID(c), c.Param("id"), input)
		dropshipIdentityReply(c, service(), row, err)
	})
	shipping.GET("/shipments", read, func(c *gin.Context) {
		ctx, tenant := c.Request.Context(), middleware.GetTenantID(c)
		rows, err := service().Find(ctx, tenant, dropship.ShipmentFilter{
			Reference: c.Query("q"), Customer: c.Query("customer"), Group: c.Query("group"), Staff: c.Query("staff"),
		})
		if err != nil {
			dropshipReply(c, nil, err)
			return
		}
		views, err := service().Views(ctx, tenant, rows)
		dropshipReply(c, gin.H{"shipments": views}, err)
	})
	shipping.GET("/shipment-filters", read, func(c *gin.Context) {
		options, err := service().ListFilters(c.Request.Context(), middleware.GetTenantID(c))
		dropshipReply(c, gin.H{"filters": options}, err)
	})
	shipping.GET("/shipments/:id/events", read, func(c *gin.Context) {
		rows, err := service().Events(c.Request.Context(), middleware.GetTenantID(c), c.Param("id"))
		dropshipReply(c, gin.H{"events": rows}, err)
	})
	shipping.POST("/shipments", write, func(c *gin.Context) {
		var input dropship.Input
		if !bindDropship(c, &input) {
			return
		}
		row, err := service().Create(c.Request.Context(), middleware.GetTenantID(c), middleware.GetUserID(c), input)
		dropshipReply(c, gin.H{"shipment": dropship.ViewOf(row)}, err)
	})
	shipping.POST("/shipments/:id/refresh", write, func(c *gin.Context) {
		row, err := service().Refresh(c.Request.Context(), middleware.GetTenantID(c), c.Param("id"), "")
		dropshipReply(c, gin.H{"shipment": dropship.ViewOf(row)}, err)
	})
	shipping.POST("/shipments/:id/accounting/refresh", admin, func(c *gin.Context) {
		err := service().RefreshAccounting(c.Request.Context(), middleware.GetTenantID(c), c.Param("id"))
		dropshipReply(c, gin.H{"success": true}, err)
	})
	shipping.POST("/shipments/:id/paid", admin, func(c *gin.Context) {
		var input dropship.PaymentInput
		if !bindDropship(c, &input) {
			return
		}
		err := service().MarkPaid(c.Request.Context(), middleware.GetTenantID(c), middleware.GetUserID(c), c.Param("id"), input)
		dropshipReply(c, gin.H{"success": true}, err)
	})
}

func bindDropship(c *gin.Context, input any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	if err := c.ShouldBindJSON(input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_input"})
		return false
	}
	return true
}

func dropshipReply(c *gin.Context, payload gin.H, err error) {
	if err == nil {
		c.JSON(http.StatusOK, payload)
		return
	}
	var failure *dropship.Fault
	if errors.As(err, &failure) {
		c.JSON(failure.Status, gin.H{"error": failure.Code})
		return
	}
	c.JSON(http.StatusInternalServerError, gin.H{"error": "dropship_unavailable"})
}

// dropshipIdentityReply answers an assignment with the parcel as the list
// shows it (with the names of who booked and assigned it).
func dropshipIdentityReply(c *gin.Context, service *dropship.Service, row models.DropshipShipment, err error) {
	if err != nil {
		dropshipReply(c, nil, err)
		return
	}
	view, err := service.View(c.Request.Context(), middleware.GetTenantID(c), row)
	dropshipReply(c, gin.H{"shipment": view}, err)
}

// dropshipRequestHost is the host the browser called. The bundled nginx
// passes it as Host; X-Forwarded-Host is not trusted.
func dropshipRequestHost(c *gin.Context) string {
	return c.Request.Host
}
