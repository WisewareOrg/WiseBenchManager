CREATE TABLE sessions (
    token bytea PRIMARY KEY,
    until timestamptz NOT NULL,
    used timestamptz NOT NULL
);
COMMENT ON TABLE sessions IS 'Session is a sign-in: until is when it ends at the latest, and used when it was last used. The token is a hash of the one in the browser, so nobody can sign in with what is stored.';
