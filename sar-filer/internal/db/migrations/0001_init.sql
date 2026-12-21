-- 0001_init: bank, filing, filing_event exactly as the blueprint's Audit trail tab.
create extension if not exists pgcrypto;

create table if not exists bank (
  id            uuid primary key default gen_random_uuid(),
  legal_name    text not null,
  tin           text not null,
  regulator     text not null,
  rssd_id       text,
  environment   text not null check (environment in ('sandbox','production')) default 'sandbox',
  setup_status  text not null check (setup_status in ('draft','test_passed','live')) default 'draft',
  config        jsonb not null default '{}'::jsonb,
  created_at    timestamptz not null default now()
);

create table if not exists filing (
  id            uuid primary key default gen_random_uuid(),
  bank_id       uuid not null references bank(id),
  case_id       text not null,
  type          text not null check (type in ('initial','correct','continuing')) default 'initial',
  prior_bsa_id  char(14),
  status        text not null check (status in ('draft','ready','approved','transmitted','accepted','rejected')) default 'draft',
  fields        jsonb not null default '{}'::jsonb,
  xml           bytea,
  xml_sha256    char(64),
  file_name     text,
  bsa_id        char(14),
  due_at        timestamptz,
  created_at    timestamptz not null default now()
);
create index if not exists filing_bank_status_idx on filing(bank_id, status);
create index if not exists filing_case_idx on filing(bank_id, case_id);
-- One batch file name per bank: the receipt is matched back by this name.
create unique index if not exists filing_file_name_uidx on filing(bank_id, file_name) where file_name is not null;

create table if not exists filing_event (
  id          bigserial primary key,
  bank_id     uuid not null references bank(id),
  filing_id   uuid references filing(id),
  at          timestamptz not null default now(),
  actor       text not null,
  action      text not null,
  detail      jsonb not null default '{}'::jsonb,
  prev_hash   char(64) not null,
  hash        char(64) not null
);
create index if not exists filing_event_bank_at_idx on filing_event(bank_id, id);
create index if not exists filing_event_filing_idx on filing_event(filing_id);

-- Append-only, belt and braces: a trigger that refuses UPDATE and DELETE even for
-- the table owner, plus a least-privilege role for the running app that is never
-- granted UPDATE or DELETE on this table.
create or replace function filing_event_append_only() returns trigger
language plpgsql as $$
begin
  raise exception 'filing_event is append-only: % is not allowed', tg_op
    using errcode = 'insufficient_privilege';
end $$;

drop trigger if exists filing_event_no_update_delete on filing_event;
create trigger filing_event_no_update_delete
  before update or delete on filing_event
  for each row execute function filing_event_append_only();

do $$ begin
  if not exists (select 1 from pg_roles where rolname = 'sar_app') then
    create role sar_app nologin;
  end if;
end $$;
grant select, insert, update on bank, filing to sar_app;
grant select, insert on filing_event to sar_app;
grant usage, select on sequence filing_event_id_seq to sar_app;
revoke update, delete, truncate on filing_event from sar_app;
