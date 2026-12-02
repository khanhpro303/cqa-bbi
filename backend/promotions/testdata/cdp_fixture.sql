-- Load into a new local PostgreSQL test database before TestCDPReadOnlyFixture.
CREATE TABLE sample_promotion (
  id int PRIMARY KEY,
  program_code text NOT NULL UNIQUE,
  program_name text NOT NULL,
  starts_at timestamptz NOT NULL,
  ends_at timestamptz NOT NULL,
  promotion_scope text NOT NULL DEFAULT 'product',
  promotion_type text NOT NULL DEFAULT 'buy_gift',
  status text NOT NULL DEFAULT 'active',
  usage_mode text DEFAULT 'multiple',
  warn_if_used boolean,
  note text,
  deleted_at timestamptz
);

-- No rows are visible unless the client explicitly starts a read-only transaction.
CREATE VIEW za_promotion AS
SELECT * FROM sample_promotion WHERE current_setting('transaction_read_only') = 'on';

CREATE TABLE za_promotion_condition (
  id int PRIMARY KEY,
  promotion_id int NOT NULL REFERENCES sample_promotion,
  condition_code text,
  sort_order int,
  min_invoice_amount numeric(20, 2),
  buy_quantity int,
  buy_target_skus jsonb,
  buy_target_ids jsonb,
  gift_quantity int,
  gift_target_skus jsonb,
  gift_target_ids jsonb,
  discount_type text,
  discount_value numeric(20, 2),
  discount_quantity int,
  discount_target_skus jsonb,
  discount_target_ids jsonb,
  deleted_at timestamptz
);

INSERT INTO sample_promotion (id, program_code, program_name, starts_at, ends_at, status, deleted_at) VALUES
  (1, 'LIVE', 'Mua 5 tặng 1', NOW() - INTERVAL '1 hour', NOW() + INTERVAL '1 hour', 'active', NULL),
  (2, 'FUTURE', 'Chương trình sắp tới', NOW() + INTERVAL '1 hour', NOW() + INTERVAL '2 hours', 'active', NULL),
  (3, 'INACTIVE', 'Đã tắt', NOW() - INTERVAL '1 hour', NOW() + INTERVAL '1 hour', 'inactive', NULL),
  (4, 'DELETED', 'Đã xóa', NOW() - INTERVAL '1 hour', NOW() + INTERVAL '1 hour', 'active', NOW()),
  (5, 'EXPIRED', 'Đã hết hạn', NOW() - INTERVAL '2 hours', NOW() - INTERVAL '1 hour', 'active', NULL),
  (6, 'UNAPPROVED', 'Thiếu quyền', NOW() - INTERVAL '1 hour', NOW() + INTERVAL '1 hour', 'active', NULL),
  (7, 'DRAFT', 'Chưa nhập thể lệ', NOW() - INTERVAL '1 hour', NOW() + INTERVAL '1 hour', 'inactive', NULL),
  (8, 'MALFORMED', 'Một bậc không hợp lệ', NOW() - INTERVAL '1 hour', NOW() + INTERVAL '1 hour', 'active', NULL);

UPDATE sample_promotion SET note = 'Additional fixture terms' WHERE id = 2;

INSERT INTO za_promotion_condition (id, promotion_id, condition_code, sort_order, buy_quantity, buy_target_skus, gift_quantity, gift_target_skus, deleted_at) VALUES
  (1, 1, 'SECOND', 2, 10, '["A1"]', 2, '["B"]', NULL),
  (2, 1, 'FIRST', 1, 5, '["A1", "A2"]', 1, '["B"]', NULL),
  (3, 1, 'SOFT-DELETED', 0, 1, '["A1"]', 50, '["B"]', NOW()),
  (4, 2, 'UPCOMING', 0, 5, '["A1"]', 1, '["B"]', NULL),
  (5, 3, 'EXCLUDED', 0, 5, '["A1"]', 1, '["B"]', NULL),
  (6, 4, 'EXCLUDED', 0, 5, '["A1"]', 1, '["B"]', NULL),
  (7, 5, 'EXCLUDED', 0, 5, '["A1"]', 1, '["B"]', NULL),
  (8, 6, 'EXCLUDED', 0, 5, '["A1"]', 1, '["B"]', NULL),
  (9, 8, 'VALID-TIER', 0, 5, '["A1"]', 1, '["B"]', NULL),
  (10, 8, 'BROKEN-TIER', 1, 5, '{"wrong":"A1"}', 2, '["B"]', NULL);
