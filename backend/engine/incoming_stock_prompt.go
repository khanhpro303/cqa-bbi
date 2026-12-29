package engine

const ToolLookupIncomingStock = "lookup_incoming_stock"

func IncomingStockToolAllowed(p *GroupPermissionContext) bool {
	if p == nil || !p.ToolAllowed(ToolLookupIncomingStock) {
		return false
	}
	allowed, _, _ := p.IsResourceAllowed("inventory")
	return allowed
}
