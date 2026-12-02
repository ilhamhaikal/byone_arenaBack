DROP TABLE IF EXISTS cash_deposit_items;
DROP TABLE IF EXISTS cash_deposits;
DELETE FROM app_settings WHERE key = 'deposit_admin_period';
