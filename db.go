package main

import (
	"database/sql"
	"fmt"

	_ "modernc.org/sqlite" // pure Go, so CGO_ENABLED=0 cross-compiles
)

func openDB(path string) (*sql.DB, error) {
	dsn := "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return db, nil
}

// migrations run in order, once each. Only ever append to this list: the
// previous release may still be running against the new schema for a few
// seconds during a deploy, and rolling back doesn't undo a migration.
//
// Money is always stored as an integer number of minor units (paise for INR).
var migrations = []string{
	`CREATE TABLE users (
		id INTEGER PRIMARY KEY,
		username TEXT NOT NULL UNIQUE COLLATE NOCASE,
		name TEXT NOT NULL,
		password_hash TEXT NOT NULL,
		prefs TEXT NOT NULL DEFAULT '{}',
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);

	CREATE TABLE sessions (
		token_hash TEXT PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		expires_at TEXT NOT NULL,
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE INDEX sessions_user ON sessions(user_id);

	-- Where money lives: bank accounts, cash, wallets, credit cards.
	CREATE TABLE accounts (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		name TEXT NOT NULL,
		kind TEXT NOT NULL CHECK (kind IN ('bank', 'cash', 'wallet', 'card', 'savings', 'investment')),
		institution TEXT NOT NULL DEFAULT '',
		last4 TEXT NOT NULL DEFAULT '',
		color TEXT NOT NULL,
		icon TEXT NOT NULL,
		opening_balance INTEGER NOT NULL DEFAULT 0,
		include_in_total INTEGER NOT NULL DEFAULT 1,
		archived INTEGER NOT NULL DEFAULT 0,
		sort_order INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE INDEX accounts_user ON accounts(user_id);

	CREATE TABLE categories (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		kind TEXT NOT NULL CHECK (kind IN ('expense', 'income')),
		name TEXT NOT NULL,
		icon TEXT NOT NULL,
		color TEXT NOT NULL,
		archived INTEGER NOT NULL DEFAULT 0,
		sort_order INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE INDEX categories_user ON categories(user_id);

	-- People you lend to or borrow from.
	CREATE TABLE people (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		name TEXT NOT NULL,
		phone TEXT NOT NULL DEFAULT '',
		note TEXT NOT NULL DEFAULT '',
		color TEXT NOT NULL,
		archived INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE INDEX people_user ON people(user_id);

	-- Every movement of money. kind decides which side it touches:
	--   expense, income   one account, a category
	--   transfer          account_id -> to_account_id
	--   lend, repay       money leaves account_id to person_id (they owe you more / you owe less)
	--   borrow, collect   money arrives in account_id from person_id (you owe more / they owe less)
	-- occurred_at is the user's local wall-clock time, 'YYYY-MM-DDTHH:MM'.
	-- source and ref are for automatic capture later (UPI reference numbers, SMS).
	CREATE TABLE transactions (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		kind TEXT NOT NULL CHECK (kind IN ('expense', 'income', 'transfer', 'lend', 'borrow', 'collect', 'repay')),
		amount INTEGER NOT NULL CHECK (amount > 0),
		account_id INTEGER NOT NULL REFERENCES accounts(id) ON DELETE RESTRICT,
		to_account_id INTEGER REFERENCES accounts(id) ON DELETE RESTRICT,
		category_id INTEGER REFERENCES categories(id) ON DELETE SET NULL,
		person_id INTEGER REFERENCES people(id) ON DELETE RESTRICT,
		note TEXT NOT NULL DEFAULT '',
		occurred_at TEXT NOT NULL,
		source TEXT NOT NULL DEFAULT 'manual',
		ref TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
		updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
		CHECK ((kind = 'transfer') = (to_account_id IS NOT NULL)),
		CHECK ((kind IN ('lend', 'borrow', 'collect', 'repay')) = (person_id IS NOT NULL))
	);
	CREATE INDEX transactions_user_time ON transactions(user_id, occurred_at DESC, id DESC);
	CREATE INDEX transactions_account ON transactions(account_id);
	CREATE INDEX transactions_to_account ON transactions(to_account_id) WHERE to_account_id IS NOT NULL;
	CREATE INDEX transactions_person ON transactions(person_id) WHERE person_id IS NOT NULL;
	CREATE INDEX transactions_category ON transactions(category_id) WHERE category_id IS NOT NULL;

	-- Monthly budgets. category_id NULL is the overall budget.
	CREATE TABLE budgets (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		category_id INTEGER REFERENCES categories(id) ON DELETE CASCADE,
		amount INTEGER NOT NULL CHECK (amount > 0),
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE UNIQUE INDEX budgets_user_category ON budgets(user_id, IFNULL(category_id, 0));`,

	// payee is the UPI ID (VPA) a scanned payment went to, lowercased. The last
	// transaction to a payee is how Kosh remembers its category, person and account.
	`ALTER TABLE transactions ADD COLUMN payee TEXT NOT NULL DEFAULT '';
	CREATE INDEX transactions_payee ON transactions(user_id, payee, occurred_at DESC) WHERE payee != '';`,

	// A pending UPI payment: the money left your account but the payment app
	// didn't confirm it. It counts in balances until you mark it done or refunded.
	`ALTER TABLE transactions ADD COLUMN status TEXT NOT NULL DEFAULT 'done' CHECK (status IN ('done', 'pending'));
	CREATE INDEX transactions_pending ON transactions(user_id) WHERE status = 'pending';`,

	// Pending payments were dropped as a feature; settle any that were saved.
	// The status column stays (columns are only ever added) and is unused.
	`UPDATE transactions SET status = 'done' WHERE status = 'pending';`,

	// More than one person can use a Kosh. The first account is the owner, who
	// invites others with one-time links. Each person's money stays separate.
	// used_at marks an invite spent even if the person it made is later removed.
	`ALTER TABLE users ADD COLUMN is_owner INTEGER NOT NULL DEFAULT 0;
	UPDATE users SET is_owner = 1 WHERE id = (SELECT MIN(id) FROM users);

	CREATE TABLE invites (
		id INTEGER PRIMARY KEY,
		token_hash TEXT NOT NULL UNIQUE,
		created_by INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		expires_at TEXT NOT NULL,
		used_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
		used_at TEXT,
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);

	-- Sign-in with Google (through Sideyard). provider_id is Google's stable
	-- user ID; email is only for showing which account is connected. Someone
	-- who signed up with Google has an empty password_hash until they set one.
	CREATE TABLE identities (
		provider TEXT NOT NULL,
		provider_id TEXT NOT NULL,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		email TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
		PRIMARY KEY (provider, provider_id)
	);
	CREATE UNIQUE INDEX identities_user ON identities(user_id, provider);`,

	// Auto-capture: an iPhone automation forwards bank and UPI messages to
	// POST /api/capture/{token}. The token only lets a phone send messages in;
	// it's kept as is so Settings can show the link again. timezone turns the
	// time a message arrived into the user's wall-clock time.
	`CREATE TABLE capture_keys (
		user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
		token TEXT NOT NULL UNIQUE,
		timezone TEXT NOT NULL DEFAULT 'Asia/Kolkata',
		last_used_at TEXT,
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);

	-- Each bank message Kosh understood. status: 'review' waits for you,
	-- 'saved' became (or matched) transaction_id, 'dismissed' you said no.
	-- Messages that aren't money moving are never stored.
	CREATE TABLE captures (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		text TEXT NOT NULL,
		text_hash TEXT NOT NULL,
		direction TEXT NOT NULL CHECK (direction IN ('debit', 'credit')),
		amount INTEGER NOT NULL CHECK (amount > 0),
		account_id INTEGER REFERENCES accounts(id) ON DELETE SET NULL,
		bank TEXT NOT NULL DEFAULT '',
		last4 TEXT NOT NULL DEFAULT '',
		payee TEXT NOT NULL DEFAULT '',
		merchant TEXT NOT NULL DEFAULT '',
		ref TEXT NOT NULL DEFAULT '',
		occurred_at TEXT NOT NULL,
		status TEXT NOT NULL DEFAULT 'review' CHECK (status IN ('review', 'saved', 'dismissed')),
		transaction_id INTEGER REFERENCES transactions(id) ON DELETE SET NULL,
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE UNIQUE INDEX captures_text ON captures(user_id, text_hash);
	-- The same payment told twice (bank SMS and a UPI app's) shares a reference.
	-- Out of one account and into another with one reference is a transfer, so direction is part of it.
	CREATE UNIQUE INDEX captures_ref ON captures(user_id, ref, direction) WHERE ref != '';
	CREATE INDEX captures_review ON captures(user_id, occurred_at DESC) WHERE status = 'review';
	CREATE INDEX captures_merchant ON captures(user_id, merchant) WHERE status = 'saved';
	CREATE INDEX captures_transaction ON captures(transaction_id) WHERE transaction_id IS NOT NULL;`,

	// Vehicles: the garage, what was done to each (fuel, service, other costs,
	// odometer readings) and their papers with expiry dates.
	//
	// A log paid from an account points at its transaction; that link is how
	// an expense in Money belongs to a vehicle. amount and occurred_on are kept
	// in step with the transaction, and stay when Money is erased.
	// litres is in millilitres; odometer in km.
	// A document with no vehicle is yours, like a driving licence. No
	// expires_on means it doesn't expire (lifetime road tax, an RC).
	`CREATE TABLE vehicles (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		kind TEXT NOT NULL CHECK (kind IN ('car', 'bike', 'scooter', 'other')),
		name TEXT NOT NULL,
		make TEXT NOT NULL DEFAULT '',
		model TEXT NOT NULL DEFAULT '',
		year INTEGER,
		reg_number TEXT NOT NULL DEFAULT '',
		fuel TEXT NOT NULL DEFAULT 'petrol' CHECK (fuel IN ('petrol', 'diesel', 'cng', 'ev', 'hybrid')),
		color TEXT NOT NULL,
		archived INTEGER NOT NULL DEFAULT 0,
		sort_order INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE INDEX vehicles_user ON vehicles(user_id);

	CREATE TABLE vehicle_logs (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		vehicle_id INTEGER NOT NULL REFERENCES vehicles(id) ON DELETE CASCADE,
		kind TEXT NOT NULL CHECK (kind IN ('fuel', 'service', 'expense', 'odometer')),
		occurred_on TEXT NOT NULL,
		odometer INTEGER CHECK (odometer IS NULL OR odometer >= 0),
		litres INTEGER CHECK (litres IS NULL OR litres > 0),
		full_tank INTEGER NOT NULL DEFAULT 0,
		title TEXT NOT NULL DEFAULT '',
		amount INTEGER NOT NULL DEFAULT 0 CHECK (amount >= 0),
		note TEXT NOT NULL DEFAULT '',
		transaction_id INTEGER UNIQUE REFERENCES transactions(id) ON DELETE SET NULL,
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE INDEX vehicle_logs_user ON vehicle_logs(user_id, occurred_on DESC);
	CREATE INDEX vehicle_logs_vehicle ON vehicle_logs(vehicle_id, occurred_on DESC);

	CREATE TABLE vehicle_documents (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		vehicle_id INTEGER REFERENCES vehicles(id) ON DELETE CASCADE,
		type TEXT NOT NULL CHECK (type IN ('rc', 'insurance', 'puc', 'road_tax', 'fitness', 'permit', 'licence', 'warranty', 'other')),
		title TEXT NOT NULL DEFAULT '',
		number TEXT NOT NULL DEFAULT '',
		issuer TEXT NOT NULL DEFAULT '',
		issued_on TEXT,
		expires_on TEXT,
		amount INTEGER NOT NULL DEFAULT 0 CHECK (amount >= 0),
		note TEXT NOT NULL DEFAULT '',
		file_key TEXT NOT NULL DEFAULT '',
		file_name TEXT NOT NULL DEFAULT '',
		file_type TEXT NOT NULL DEFAULT '',
		file_size INTEGER NOT NULL DEFAULT 0,
		transaction_id INTEGER REFERENCES transactions(id) ON DELETE SET NULL,
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
		updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE INDEX vehicle_documents_user ON vehicle_documents(user_id, expires_on);
	CREATE INDEX vehicle_documents_vehicle ON vehicle_documents(vehicle_id);`,

	// Service schedules ("oil change every 3,000 km or 6 months") and
	// reminders: phones subscribed to Web Push, a private calendar feed, and
	// what's been sent so the daily job never says the same thing twice.
	`CREATE TABLE service_rules (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		vehicle_id INTEGER NOT NULL REFERENCES vehicles(id) ON DELETE CASCADE,
		title TEXT NOT NULL,
		every_km INTEGER CHECK (every_km IS NULL OR every_km > 0),
		every_months INTEGER CHECK (every_months IS NULL OR every_months > 0),
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
		CHECK (every_km IS NOT NULL OR every_months IS NOT NULL)
	);
	CREATE INDEX service_rules_vehicle ON service_rules(vehicle_id);
	CREATE INDEX service_rules_user ON service_rules(user_id);

	CREATE TABLE push_subscriptions (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		endpoint TEXT NOT NULL UNIQUE,
		p256dh TEXT NOT NULL,
		auth TEXT NOT NULL,
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE INDEX push_subscriptions_user ON push_subscriptions(user_id);

	CREATE TABLE calendar_keys (
		user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
		token TEXT NOT NULL UNIQUE,
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);

	CREATE TABLE reminders_sent (
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		key TEXT NOT NULL,
		sent_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
		PRIMARY KEY (user_id, key)
	);`,

	// AI agents. A connection is either a key you hand an agent yourself
	// (Instinct on WhatsApp, OpenClaw…) or what an assistant like Grok,
	// ChatGPT or Claude gets by signing in with OAuth. scope is 'read' or
	// 'write'. Only hashes of keys and tokens are kept. An OAuth access token
	// expires; its refresh token rotates on use.
	//
	// oauth_clients are the apps that registered (dynamic registration) or
	// that Kosh looked up from their metadata URL. oauth_codes live minutes.
	`CREATE TABLE agent_connections (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		name TEXT NOT NULL,
		kind TEXT NOT NULL CHECK (kind IN ('key', 'oauth')),
		scope TEXT NOT NULL CHECK (scope IN ('read', 'write')),
		client_id TEXT NOT NULL DEFAULT '',
		key_hash TEXT UNIQUE,
		access_hash TEXT UNIQUE,
		access_expires_at TEXT,
		refresh_hash TEXT UNIQUE,
		last_used_at TEXT,
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE INDEX agent_connections_user ON agent_connections(user_id);

	CREATE TABLE oauth_clients (
		client_id TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		redirect_uris TEXT NOT NULL,
		metadata_url INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);

	CREATE TABLE oauth_codes (
		code_hash TEXT PRIMARY KEY,
		client_id TEXT NOT NULL,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		redirect_uri TEXT NOT NULL,
		code_challenge TEXT NOT NULL,
		scope TEXT NOT NULL,
		resource TEXT NOT NULL DEFAULT '',
		expires_at TEXT NOT NULL
	);`,

	// What a category is for, when Kosh needs to know: 'interest' (interest
	// the bank paid you), 'interest-given' (interest given away to charity),
	// 'charges' (bank charges). Everyone's starter "Interest" category is
	// interest.
	`ALTER TABLE categories ADD COLUMN role TEXT NOT NULL DEFAULT '';
	UPDATE categories SET role = 'interest' WHERE kind = 'income' AND name = 'Interest';`,
	// A loan written off as an expense remembers who it was lent to
	// (writeoff.go), so it stays in that person's history.
	`ALTER TABLE transactions ADD COLUMN lost_from_person_id INTEGER REFERENCES people(id) ON DELETE SET NULL;`,

	// Work (work.go): clients you build for, their projects, the accounts
	// things are registered under, everything that renews (domains, hosting,
	// SSL…), AMCs and other recurring charges, and the bills they make.
	//
	// work_logins never holds a password: only which account it is and where
	// the password is kept.
	//
	// A bill made from an AMC or a renewal is unique per cycle (period), so
	// making bills again, from a retried job or two phones at once, never
	// bills a client twice. source_id has no foreign key: a bill outlives the
	// AMC or item it came from. Money is in paise; dates are YYYY-MM-DD.
	`CREATE TABLE work_clients (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		name TEXT NOT NULL,
		company TEXT NOT NULL DEFAULT '',
		phone TEXT NOT NULL DEFAULT '',
		email TEXT NOT NULL DEFAULT '',
		note TEXT NOT NULL DEFAULT '',
		color TEXT NOT NULL,
		archived INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE INDEX work_clients_user ON work_clients(user_id);

	CREATE TABLE work_projects (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		client_id INTEGER REFERENCES work_clients(id) ON DELETE SET NULL,
		name TEXT NOT NULL,
		url TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL DEFAULT 'live' CHECK (status IN ('building', 'live', 'paused', 'handed_over', 'closed')),
		started_on TEXT,
		note TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE INDEX work_projects_user ON work_projects(user_id);
	CREATE INDEX work_projects_client ON work_projects(client_id);

	CREATE TABLE work_logins (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		provider TEXT NOT NULL,
		username TEXT NOT NULL DEFAULT '',
		owner TEXT NOT NULL DEFAULT 'me' CHECK (owner IN ('me', 'client')),
		client_id INTEGER REFERENCES work_clients(id) ON DELETE SET NULL,
		saved_in TEXT NOT NULL DEFAULT '',
		two_factor INTEGER NOT NULL DEFAULT 0,
		note TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE INDEX work_logins_user ON work_logins(user_id);

	-- billing: mine (you pay, nobody is billed), bill (you pay, then bill
	-- the client charge, collect_days before it expires), client (the client
	-- pays the provider), amc (covered by their AMC).
	CREATE TABLE work_items (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		kind TEXT NOT NULL CHECK (kind IN ('domain', 'hosting', 'ssl', 'email', 'server', 'app_store', 'software', 'other')),
		name TEXT NOT NULL,
		project_id INTEGER REFERENCES work_projects(id) ON DELETE SET NULL,
		client_id INTEGER REFERENCES work_clients(id) ON DELETE SET NULL,
		provider TEXT NOT NULL DEFAULT '',
		login_id INTEGER REFERENCES work_logins(id) ON DELETE SET NULL,
		expires_on TEXT,
		auto_renew INTEGER NOT NULL DEFAULT 0,
		every_months INTEGER NOT NULL DEFAULT 12 CHECK (every_months BETWEEN 1 AND 120),
		cost INTEGER NOT NULL DEFAULT 0 CHECK (cost >= 0),
		billing TEXT NOT NULL DEFAULT 'mine' CHECK (billing IN ('mine', 'bill', 'client', 'amc')),
		charge INTEGER NOT NULL DEFAULT 0 CHECK (charge >= 0),
		collect_days INTEGER NOT NULL DEFAULT 30 CHECK (collect_days BETWEEN 0 AND 180),
		checked_at TEXT,
		check_note TEXT NOT NULL DEFAULT '',
		registrar TEXT NOT NULL DEFAULT '',
		nameservers TEXT NOT NULL DEFAULT '',
		domain_status TEXT NOT NULL DEFAULT '',
		registered_on TEXT,
		note TEXT NOT NULL DEFAULT '',
		archived INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
		updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE INDEX work_items_user ON work_items(user_id, expires_on);
	CREATE INDEX work_items_check ON work_items(kind, checked_at) WHERE archived = 0;

	CREATE TABLE work_renewals (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		item_id INTEGER NOT NULL REFERENCES work_items(id) ON DELETE CASCADE,
		renewed_on TEXT NOT NULL,
		from_date TEXT,
		to_date TEXT NOT NULL,
		amount INTEGER NOT NULL DEFAULT 0 CHECK (amount >= 0),
		transaction_id INTEGER UNIQUE REFERENCES transactions(id) ON DELETE SET NULL,
		source TEXT NOT NULL DEFAULT 'manual' CHECK (source IN ('manual', 'lookup')),
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE INDEX work_renewals_item ON work_renewals(item_id, to_date DESC);
	CREATE INDEX work_renewals_user ON work_renewals(user_id);

	CREATE TABLE work_plans (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		client_id INTEGER NOT NULL REFERENCES work_clients(id) ON DELETE CASCADE,
		project_id INTEGER REFERENCES work_projects(id) ON DELETE SET NULL,
		title TEXT NOT NULL,
		amount INTEGER NOT NULL CHECK (amount > 0),
		every_months INTEGER NOT NULL DEFAULT 12 CHECK (every_months BETWEEN 1 AND 120),
		next_on TEXT NOT NULL,
		active INTEGER NOT NULL DEFAULT 1,
		note TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE INDEX work_plans_user ON work_plans(user_id);

	CREATE TABLE work_bills (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		client_id INTEGER NOT NULL REFERENCES work_clients(id) ON DELETE CASCADE,
		project_id INTEGER REFERENCES work_projects(id) ON DELETE SET NULL,
		source TEXT NOT NULL CHECK (source IN ('plan', 'item', 'manual')),
		source_id INTEGER,
		period TEXT NOT NULL DEFAULT '',
		title TEXT NOT NULL,
		amount INTEGER NOT NULL CHECK (amount > 0),
		tax INTEGER NOT NULL DEFAULT 0 CHECK (tax >= 0),
		due_on TEXT NOT NULL,
		status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'paid', 'waived')),
		requested_on TEXT,
		paid_on TEXT,
		transaction_id INTEGER UNIQUE REFERENCES transactions(id) ON DELETE SET NULL,
		note TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
		updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
		CHECK ((source = 'manual') = (source_id IS NULL))
	);
	CREATE UNIQUE INDEX work_bills_cycle ON work_bills(user_id, source, source_id, period) WHERE source != 'manual';
	CREATE INDEX work_bills_user ON work_bills(user_id, status, due_on);
	CREATE INDEX work_bills_client ON work_bills(client_id);`,

	// Friends (friends.go): a Person can be shared with a read-only link,
	// and linked to the matching Person in a friend's Kosh. linked_person_id
	// is set on both sides. pair_id is the friend's copy of a loan entry; a
	// pair is real only while both entries point at each other, so a deleted
	// entry (or a reused id) shows up as a broken pair. It has no foreign key
	// on purpose: the friend must see that the entry is gone. pair_sig is
	// what the entry said when both sides last agreed ('' if they never
	// did), so a change shows to the side that didn't make it.
	//
	// person_shares.token is kept as is so the link can be shown again.
	// friend_dismissals remembers what you chose to ignore, by the friend's
	// entry and what it said then; it shows again if that changes.
	`ALTER TABLE people ADD COLUMN linked_person_id INTEGER REFERENCES people(id) ON DELETE SET NULL;
	CREATE UNIQUE INDEX people_linked ON people(linked_person_id) WHERE linked_person_id IS NOT NULL;
	ALTER TABLE transactions ADD COLUMN pair_id INTEGER;
	ALTER TABLE transactions ADD COLUMN pair_sig TEXT NOT NULL DEFAULT '';
	CREATE INDEX transactions_pair ON transactions(pair_id) WHERE pair_id IS NOT NULL;
	CREATE INDEX transactions_lost_from ON transactions(lost_from_person_id) WHERE lost_from_person_id IS NOT NULL;

	CREATE TABLE person_shares (
		person_id INTEGER PRIMARY KEY REFERENCES people(id) ON DELETE CASCADE,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		token TEXT NOT NULL UNIQUE,
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE INDEX person_shares_user ON person_shares(user_id);

	CREATE TABLE friend_dismissals (
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		tx_id INTEGER NOT NULL,
		key TEXT NOT NULL,
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
		PRIMARY KEY (user_id, tx_id)
	);`,
	// Which parts of Kosh an agent connection may see (agent_sections.go);
	// NULL is everything, as before.
	`ALTER TABLE agent_connections ADD COLUMN sections TEXT;`,
	// Invest, part one: the money plan, goals, gold and silver, and zakat
	// (invest.go). Amounts in paise, weights in milligrams, fineness in
	// parts per thousand.
	`CREATE TABLE invest_plans (
		user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
		emergency_months INTEGER NOT NULL DEFAULT 6,
		emergency_account_id INTEGER REFERENCES accounts(id) ON DELETE SET NULL,
		buckets TEXT NOT NULL DEFAULT '[]',
		zakat_on TEXT,
		nisab TEXT NOT NULL DEFAULT 'silver',
		stock_zakat TEXT NOT NULL DEFAULT 'market',
		updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);

	CREATE TABLE invest_goals (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		name TEXT NOT NULL,
		target INTEGER NOT NULL,
		target_on TEXT,
		saved INTEGER NOT NULL DEFAULT 0,
		archived INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE INDEX invest_goals_user ON invest_goals(user_id);

	CREATE TABLE invest_metals (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		metal TEXT NOT NULL,
		name TEXT NOT NULL,
		weight_mg INTEGER NOT NULL,
		fineness INTEGER NOT NULL,
		bought_on TEXT,
		cost INTEGER NOT NULL DEFAULT 0,
		sold_on TEXT,
		note TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE INDEX invest_metals_user ON invest_metals(user_id);

	CREATE TABLE invest_rates (
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		metal TEXT NOT NULL,
		on_date TEXT NOT NULL,
		per_gram INTEGER NOT NULL,
		source TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
		PRIMARY KEY (user_id, metal, on_date)
	);

	CREATE TABLE invest_zakat (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		due_on TEXT NOT NULL,
		amount INTEGER NOT NULL,
		paid_on TEXT NOT NULL,
		transaction_id INTEGER REFERENCES transactions(id) ON DELETE SET NULL,
		net INTEGER NOT NULL,
		nisab INTEGER,
		lines TEXT NOT NULL DEFAULT '[]',
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE INDEX invest_zakat_user ON invest_zakat(user_id);`,

	// Invest, part two: shares and funds. An asset is one instrument, shared
	// by everyone (no user data in it). Trades are what someone bought and
	// sold; a broker sync keeps the broker's own view of what is held, which
	// wins over trades for that broker.
	`CREATE TABLE invest_assets (
		id INTEGER PRIMARY KEY,
		key TEXT NOT NULL UNIQUE,
		isin TEXT,
		symbol TEXT NOT NULL DEFAULT '',
		exchange TEXT NOT NULL DEFAULT '',
		name TEXT NOT NULL DEFAULT '',
		kind TEXT NOT NULL DEFAULT 'stock',
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);

	CREATE TABLE invest_trades (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		asset_id INTEGER NOT NULL REFERENCES invest_assets(id),
		broker TEXT NOT NULL DEFAULT 'own',
		side TEXT NOT NULL,
		qty_milli INTEGER NOT NULL,
		amount INTEGER NOT NULL,
		charges INTEGER NOT NULL DEFAULT 0,
		traded_on TEXT NOT NULL,
		source TEXT NOT NULL DEFAULT 'manual',
		external_id TEXT,
		note TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE INDEX invest_trades_user ON invest_trades(user_id, asset_id);
	CREATE UNIQUE INDEX invest_trades_external ON invest_trades(user_id, broker, external_id) WHERE external_id IS NOT NULL;

	CREATE TABLE invest_broker_holdings (
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		broker TEXT NOT NULL,
		asset_id INTEGER NOT NULL REFERENCES invest_assets(id),
		qty_milli INTEGER NOT NULL,
		cost INTEGER NOT NULL,
		value INTEGER,
		priced_on TEXT,
		PRIMARY KEY (user_id, broker, asset_id)
	);

	CREATE TABLE invest_broker_syncs (
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		broker TEXT NOT NULL,
		synced_at TEXT NOT NULL,
		holdings INTEGER NOT NULL DEFAULT 0,
		note TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (user_id, broker)
	);

	CREATE TABLE invest_watch (
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		asset_id INTEGER NOT NULL REFERENCES invest_assets(id),
		note TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
		PRIMARY KEY (user_id, asset_id)
	);`,

	// Invest, part three: market data and Shariah screening
	// (invest_market.go, invest_screen.go). Prices, rates, listings and the
	// lists Kosh fetches itself are public and shared; figures, business
	// reviews and lists an agent or person submits belong to that person.
	// Prices are in hundredths of a paisa, so fund NAVs keep four decimals.
	`CREATE TABLE invest_prices (
		isin TEXT NOT NULL,
		on_date TEXT NOT NULL,
		price INTEGER NOT NULL,
		volume INTEGER,
		PRIMARY KEY (isin, on_date)
	) WITHOUT ROWID;

	CREATE TABLE invest_price_days (
		market TEXT NOT NULL,
		on_date TEXT NOT NULL,
		source TEXT NOT NULL,
		rows INTEGER NOT NULL,
		fetched_at TEXT NOT NULL,
		PRIMARY KEY (market, on_date)
	);

	CREATE TABLE invest_listings (
		isin TEXT PRIMARY KEY,
		symbol TEXT NOT NULL,
		name TEXT NOT NULL DEFAULT '',
		series TEXT NOT NULL DEFAULT '',
		exchange TEXT NOT NULL,
		last_on TEXT NOT NULL
	);
	CREATE INDEX invest_listings_symbol ON invest_listings(symbol);

	CREATE TABLE invest_market_rates (
		metal TEXT NOT NULL,
		on_date TEXT NOT NULL,
		per_gram INTEGER NOT NULL,
		source TEXT NOT NULL,
		PRIMARY KEY (metal, on_date)
	);

	CREATE TABLE invest_index_lists (
		id INTEGER PRIMARY KEY,
		user_id INTEGER REFERENCES users(id) ON DELETE CASCADE,
		index_name TEXT NOT NULL,
		as_of TEXT NOT NULL,
		source TEXT NOT NULL DEFAULT '',
		added_by TEXT NOT NULL DEFAULT '',
		members INTEGER NOT NULL,
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE INDEX invest_index_lists_name ON invest_index_lists(index_name, as_of);

	CREATE TABLE invest_index_members (
		list_id INTEGER NOT NULL REFERENCES invest_index_lists(id) ON DELETE CASCADE,
		isin TEXT NOT NULL,
		symbol TEXT NOT NULL DEFAULT '',
		industry TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (list_id, isin)
	) WITHOUT ROWID;

	CREATE TABLE invest_fundamentals (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		asset_id INTEGER NOT NULL REFERENCES invest_assets(id),
		period_end TEXT NOT NULL,
		basis TEXT NOT NULL,
		figures TEXT NOT NULL,
		submitted_by TEXT NOT NULL DEFAULT '',
		note TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE INDEX invest_fundamentals_asset ON invest_fundamentals(user_id, asset_id, period_end);

	CREATE TABLE invest_business (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		asset_id INTEGER NOT NULL REFERENCES invest_assets(id),
		verdict TEXT NOT NULL,
		summary TEXT NOT NULL,
		segments TEXT NOT NULL DEFAULT '[]',
		sources TEXT NOT NULL DEFAULT '[]',
		submitted_by TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE INDEX invest_business_asset ON invest_business(user_id, asset_id);

	CREATE TABLE invest_screens (
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		asset_id INTEGER NOT NULL REFERENCES invest_assets(id),
		verdict TEXT NOT NULL,
		reason TEXT NOT NULL,
		since TEXT NOT NULL,
		checked_at TEXT NOT NULL,
		PRIMARY KEY (user_id, asset_id)
	);`,
	// Invest, part four: the research queue (invest_research.go). Tasks are
	// work orders for agents; events are the audit trail; notes are
	// opinions (results reviews, news, theses), kept apart from the figures.
	// A second reading of figures links to the first (reading_of).
	`ALTER TABLE agent_connections ADD COLUMN capabilities TEXT;
	ALTER TABLE invest_fundamentals ADD COLUMN connection_id INTEGER;
	ALTER TABLE invest_fundamentals ADD COLUMN reading_of INTEGER;
	ALTER TABLE invest_fundamentals ADD COLUMN checked TEXT NOT NULL DEFAULT '';
	ALTER TABLE invest_fundamentals ADD COLUMN check_note TEXT NOT NULL DEFAULT '';
	ALTER TABLE invest_fundamentals ADD COLUMN playbook TEXT NOT NULL DEFAULT '';
	ALTER TABLE invest_business ADD COLUMN connection_id INTEGER;
	ALTER TABLE invest_business ADD COLUMN playbook TEXT NOT NULL DEFAULT '';

	CREATE TABLE invest_tasks (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		asset_id INTEGER NOT NULL REFERENCES invest_assets(id),
		kind TEXT NOT NULL,
		why TEXT NOT NULL,
		priority INTEGER NOT NULL,
		status TEXT NOT NULL DEFAULT 'open',
		needs TEXT NOT NULL DEFAULT '',
		ref_id INTEGER,
		period_end TEXT,
		claimed_by INTEGER,
		claimed_name TEXT NOT NULL DEFAULT '',
		lease_until TEXT,
		attempts INTEGER NOT NULL DEFAULT 0,
		result TEXT NOT NULL DEFAULT '',
		playbook TEXT NOT NULL DEFAULT '',
		created_by TEXT NOT NULL DEFAULT 'kosh',
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
		done_at TEXT
	);
	CREATE INDEX invest_tasks_queue ON invest_tasks(user_id, status, priority);
	CREATE UNIQUE INDEX invest_tasks_one_open ON invest_tasks(user_id, asset_id, kind) WHERE status IN ('open', 'claimed');

	CREATE TABLE invest_task_events (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		task_id INTEGER NOT NULL REFERENCES invest_tasks(id) ON DELETE CASCADE,
		connection_id INTEGER,
		agent TEXT NOT NULL DEFAULT '',
		event TEXT NOT NULL,
		reason TEXT NOT NULL DEFAULT '',
		detail TEXT NOT NULL DEFAULT '',
		at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE INDEX invest_task_events_user ON invest_task_events(user_id, at);
	CREATE INDEX invest_task_events_task ON invest_task_events(task_id);

	CREATE TABLE invest_notes (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		asset_id INTEGER NOT NULL REFERENCES invest_assets(id),
		kind TEXT NOT NULL,
		summary TEXT NOT NULL,
		body TEXT NOT NULL DEFAULT '{}',
		sources TEXT NOT NULL DEFAULT '[]',
		task_id INTEGER,
		connection_id INTEGER,
		submitted_by TEXT NOT NULL DEFAULT '',
		playbook TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE INDEX invest_notes_asset ON invest_notes(user_id, asset_id, kind);

	CREATE TABLE invest_filings (
		id INTEGER PRIMARY KEY,
		symbol TEXT NOT NULL,
		company TEXT NOT NULL DEFAULT '',
		subject TEXT NOT NULL DEFAULT '',
		about TEXT NOT NULL DEFAULT '',
		link TEXT NOT NULL UNIQUE,
		results INTEGER NOT NULL DEFAULT 0,
		published TEXT NOT NULL,
		seen_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE INDEX invest_filings_symbol ON invest_filings(symbol, published);

	CREATE TABLE invest_uploads (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		token_hash TEXT NOT NULL UNIQUE,
		task_id INTEGER REFERENCES invest_tasks(id) ON DELETE SET NULL,
		connection_id INTEGER,
		agent TEXT NOT NULL DEFAULT '',
		about TEXT NOT NULL DEFAULT '',
		expires_at TEXT NOT NULL,
		file_key TEXT,
		file_name TEXT NOT NULL DEFAULT '',
		file_type TEXT NOT NULL DEFAULT '',
		file_size INTEGER NOT NULL DEFAULT 0,
		sha256 TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
		uploaded_at TEXT
	);
	CREATE INDEX invest_uploads_user ON invest_uploads(user_id, task_id);`,
	// Invest, part five: dividends received, each with the share to give
	// away (purify_bp, basis points, kept from when it was recorded once
	// known). A dividend can be linked to its Money income.
	`CREATE TABLE invest_dividends (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		asset_id INTEGER NOT NULL REFERENCES invest_assets(id),
		received_on TEXT NOT NULL,
		amount INTEGER NOT NULL,
		tds INTEGER NOT NULL DEFAULT 0,
		transaction_id INTEGER UNIQUE REFERENCES transactions(id) ON DELETE SET NULL,
		purify_bp INTEGER,
		added_by TEXT NOT NULL DEFAULT '',
		note TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
	);
	CREATE INDEX invest_dividends_user ON invest_dividends(user_id, received_on);`,
	// Invest, part six: figures Kosh read itself from an uploaded Screener
	// export; how a reading compared with that file; readings the owner
	// checked by hand (the golden set) and agents' trials against them;
	// and a zakat choice per holding.
	`ALTER TABLE invest_uploads ADD COLUMN extracted TEXT;
	ALTER TABLE invest_fundamentals ADD COLUMN file_check TEXT NOT NULL DEFAULT '';
	ALTER TABLE invest_fundamentals ADD COLUMN golden INTEGER NOT NULL DEFAULT 0;
	CREATE TABLE invest_trials (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		connection_id INTEGER NOT NULL,
		agent TEXT NOT NULL DEFAULT '',
		playbook TEXT NOT NULL,
		fundamentals_id INTEGER NOT NULL,
		task_id INTEGER,
		passed INTEGER,
		detail TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
		done_at TEXT
	);
	CREATE INDEX invest_trials_conn ON invest_trials(user_id, connection_id, playbook);
	CREATE TABLE invest_asset_prefs (
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		asset_id INTEGER NOT NULL REFERENCES invest_assets(id),
		zakat TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (user_id, asset_id)
	);`,

	// Invoices (work_invoice.go): a bill gets its invoice number the first
	// time one is made from it, numbered per financial year (INV/26-27/001),
	// and keeps it. A client gets an address for the Bill to block.
	`ALTER TABLE work_bills ADD COLUMN invoice_no TEXT;
	ALTER TABLE work_bills ADD COLUMN invoiced_on TEXT;
	CREATE UNIQUE INDEX work_bills_invoice ON work_bills(user_id, invoice_no) WHERE invoice_no IS NOT NULL;
	ALTER TABLE work_clients ADD COLUMN address TEXT NOT NULL DEFAULT '';`,

	// One payment from several accounts (transactions.go): ₹800 in cash and
	// ₹200 from the bank for one ₹1,000 bill. Each account's part is an
	// ordinary expense row, so balances, budgets and statements need nothing
	// new; split_id, the first row's id, holds the parts together.
	`ALTER TABLE transactions ADD COLUMN split_id INTEGER;
	CREATE INDEX transactions_split ON transactions(split_id) WHERE split_id IS NOT NULL;`,
}

func migrate(db *sql.DB) error {
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	for i := version; i < len(migrations); i++ {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
