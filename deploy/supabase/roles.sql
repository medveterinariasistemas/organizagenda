-- Rode UMA vez no SQL Editor do projeto Supabase (como "postgres"), antes da primeira migração.
-- Troque as duas senhas por valores longos e aleatórios (ex.: python3 -c "import secrets;print(secrets.token_urlsafe(32))")
-- e guarde-as nos arquivos deploy/secrets/*_database_url, nunca no Git.
--
-- Mesmo desenho do Postgres local: o migrador é dono das tabelas; a API e o worker
-- usam um papel só com SELECT/INSERT/UPDATE/DELETE. Nenhum dos dois é superusuário.

CREATE ROLE organizagenda_migrator LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS
  PASSWORD 'TROQUE-PELA-SENHA-DO-MIGRADOR';
CREATE ROLE organizagenda_app LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS
  PASSWORD 'TROQUE-PELA-SENHA-DA-APLICACAO';

GRANT USAGE, CREATE ON SCHEMA public TO organizagenda_migrator;
GRANT USAGE ON SCHEMA extensions TO organizagenda_migrator, organizagenda_app;

-- A migração 00001 pede btree_gist; no Supabase a extensão fica no schema "extensions".
CREATE EXTENSION IF NOT EXISTS btree_gist WITH SCHEMA extensions;
ALTER ROLE organizagenda_migrator SET search_path = public, extensions;
ALTER ROLE organizagenda_app SET search_path = public, extensions;

-- As tabelas do app não são expostas pela Data API (PostgREST): anon e authenticated
-- não recebem nenhum privilégio sobre o que o migrador criar.
ALTER DEFAULT PRIVILEGES FOR ROLE organizagenda_migrator IN SCHEMA public REVOKE ALL ON TABLES FROM anon, authenticated;
ALTER DEFAULT PRIVILEGES FOR ROLE organizagenda_migrator IN SCHEMA public REVOKE ALL ON SEQUENCES FROM anon, authenticated;
ALTER DEFAULT PRIVILEGES FOR ROLE organizagenda_migrator IN SCHEMA public REVOKE ALL ON FUNCTIONS FROM anon, authenticated, PUBLIC;
