package db

// MessageWrittenBy is true of the messages one person wrote in a chat, whoever
// they are to us: a customer, or staff in a group. The bot's replies and what
// was sent from the account itself are not theirs. Its one argument is the
// person's ID on the channel.
const MessageWrittenBy = `(sender_external_id = ? AND (sender_type = 'customer' OR
	(sender_type = 'agent' AND JSON_UNQUOTE(JSON_EXTRACT(raw_data, '$.cqa_source')) = 'staff')))`

// MessageSenderSQL is MessageSender of a message m in a query.
const MessageSenderSQL = `COALESCE(NULLIF(m.sender_external_id, ''), JSON_UNQUOTE(JSON_EXTRACT(m.raw_data, '$.sender_uid')), '')`
