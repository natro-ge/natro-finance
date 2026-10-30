-- The phone a dashboard session was opened from with its fingerprint login
-- (PLAN.md section 10.1); NULL for a browser's. A session of a phone removed
-- on the Devices page stops working at once.
ALTER TABLE sessions ADD COLUMN device_id INTEGER REFERENCES devices (id);
