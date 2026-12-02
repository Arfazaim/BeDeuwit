CREATE TABLE accounts (
  id              UUID PRIMARY KEY,
  user_id         UUID NOT NULL REFERENCES users(id),
  name            TEXT NOT NULL,
  type            TEXT NOT NULL CHECK (type IN ('bank','ewallet','cash')),
  currency        CHAR(3) NOT NULL DEFAULT 'IDR',
  opening_balance NUMERIC(18,2) NOT NULL DEFAULT 0,
  balance         NUMERIC(18,2) NOT NULL DEFAULT 0,
  is_archived     BOOLEAN NOT NULL DEFAULT false,
  created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (user_id, name)
);

CREATE INDEX accounts_user_id_idx ON accounts (user_id);

CREATE TABLE categories (
  id         UUID PRIMARY KEY,
  user_id    UUID REFERENCES users(id),
  name       TEXT NOT NULL,
  type       TEXT NOT NULL CHECK (type IN ('income','expense')),
  icon       TEXT,
  color      TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX categories_user_id_idx ON categories (user_id) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX categories_system_name_type_idx ON categories (LOWER(name), type) WHERE user_id IS NULL;
CREATE UNIQUE INDEX categories_user_name_type_idx ON categories (user_id, LOWER(name), type) WHERE user_id IS NOT NULL;

INSERT INTO categories (id, user_id, name, type, icon, color) VALUES
  ('01900000-0000-7000-8000-000000000001', NULL, 'Makanan & Minuman',    'expense', 'utensils',       '#EF4444'),
  ('01900000-0000-7000-8000-000000000002', NULL, 'Transportasi',         'expense', 'car',            '#F97316'),
  ('01900000-0000-7000-8000-000000000003', NULL, 'Belanja',              'expense', 'shopping-bag',   '#F59E0B'),
  ('01900000-0000-7000-8000-000000000004', NULL, 'Tagihan & Utilitas',   'expense', 'receipt',        '#3B82F6'),
  ('01900000-0000-7000-8000-000000000005', NULL, 'Hiburan',              'expense', 'film',           '#8B5CF6'),
  ('01900000-0000-7000-8000-000000000006', NULL, 'Kesehatan',            'expense', 'heart-pulse',    '#EC4899'),
  ('01900000-0000-7000-8000-000000000007', NULL, 'Pendidikan',           'expense', 'graduation-cap', '#06B6D4'),
  ('01900000-0000-7000-8000-000000000008', NULL, 'Pengeluaran Lainnya',  'expense', 'ellipsis',       '#6B7280'),
  ('01900000-0000-7000-8000-000000000101', NULL, 'Gaji',                 'income',  'briefcase',      '#10B981'),
  ('01900000-0000-7000-8000-000000000102', NULL, 'Bonus',                'income',  'gift',           '#14B8A6'),
  ('01900000-0000-7000-8000-000000000103', NULL, 'Usaha',                'income',  'store',          '#22C55E'),
  ('01900000-0000-7000-8000-000000000104', NULL, 'Investasi',            'income',  'trending-up',    '#0EA5E9'),
  ('01900000-0000-7000-8000-000000000105', NULL, 'Hadiah',               'income',  'sparkles',       '#A855F7'),
  ('01900000-0000-7000-8000-000000000106', NULL, 'Pemasukan Lainnya',    'income',  'plus-circle',    '#6B7280');
