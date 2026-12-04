-- Why a session entered the errored state: the StopFailure hook's error class
-- (for example authentication_failed) and detail. Empty for every other state;
-- each transition rewrites it, so it never outlives the error.
ALTER TABLE sessions ADD COLUMN error_reason TEXT NOT NULL DEFAULT '';
