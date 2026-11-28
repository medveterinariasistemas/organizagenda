-- +goose Up
CREATE EXTENSION IF NOT EXISTS btree_gist;

GRANT USAGE ON SCHEMA public TO organizagenda_app;
ALTER DEFAULT PRIVILEGES FOR ROLE organizagenda_migrator IN SCHEMA public
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO organizagenda_app;
ALTER DEFAULT PRIVILEGES FOR ROLE organizagenda_migrator IN SCHEMA public
    GRANT USAGE, SELECT ON SEQUENCES TO organizagenda_app;
REVOKE ALL ON TABLE public.goose_db_version FROM organizagenda_app;

-- +goose Down
ALTER DEFAULT PRIVILEGES FOR ROLE organizagenda_migrator IN SCHEMA public
    REVOKE SELECT, INSERT, UPDATE, DELETE ON TABLES FROM organizagenda_app;
ALTER DEFAULT PRIVILEGES FOR ROLE organizagenda_migrator IN SCHEMA public
    REVOKE USAGE, SELECT ON SEQUENCES FROM organizagenda_app;
REVOKE USAGE ON SCHEMA public FROM organizagenda_app;
DROP EXTENSION btree_gist;
