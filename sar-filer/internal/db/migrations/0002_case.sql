-- 0002_case: the backlog and how cases get in.
--
-- sar_case       one row per suspicious-activity case, from arrival (import,
--                connector, or by hand) until the bank files a SAR or documents
--                a decision not to. It owns the 30/60-day clock. One case can
--                have many filings (initial, continuing, correction).
-- filing.case_ref links each filing to its case.
-- intake_mapping a bank's saved column mapping per source system.
-- connector      per-bank tokens for systems that push cases (hashed; the
--                token is shown once). A connector can only act at its bank.
-- The tracker's stage is derived in the case_tracker view, so counts, paging
-- and filters run in SQL.

create table if not exists sar_case (
  id                  uuid primary key default gen_random_uuid(),
  bank_id             uuid not null references bank(id),
  case_id             text not null,
  source              text not null default 'manual',   -- manual | import:<source> | connector:<name>
  status              text not null check (status in ('open','no_sar_review','no_sar','sar')) default 'open',
  assignee            text,                             -- user id, no user: prefix
  priority            text not null check (priority in ('high','normal','low')) default 'normal',
  alert_at            date,                             -- raised by the source system
  detected_at         date,                             -- starts the clock (31 CFR 1020.320(b)(3))
  detection_confirmed boolean not null default false,   -- a person set or confirmed detected_at
  suspect_known       boolean not null default true,    -- 30 days if known, 60 if not
  due_at              timestamptz,
  review_due_at       timestamptz,                      -- continuing-activity review, 90 days after a SAR is accepted
  subject             text not null default '',
  amount              numeric(16,2),
  category            text not null default '',
  data                jsonb not null default '{}'::jsonb, -- {values: {intake key: value}, raw: {column: cell}, row, file}
  decision_reason     text,
  proposed_by         text,
  decided_by          text,
  decided_at          timestamptz,
  created_at          timestamptz not null default now(),
  updated_at          timestamptz not null default now(),
  constraint sar_case_no_sar_reason check (status not in ('no_sar_review','no_sar') or length(trim(coalesce(decision_reason,''))) >= 10)
);
create unique index if not exists sar_case_bank_case_uidx on sar_case(bank_id, case_id);
create index if not exists sar_case_bank_status_idx on sar_case(bank_id, status, due_at);

alter table filing add column if not exists case_ref uuid references sar_case(id);
create index if not exists filing_case_ref_idx on filing(case_ref, created_at desc);

-- Every existing filing gets its case (one per bank + case id).
insert into sar_case(bank_id, case_id, source, status, detected_at, detection_confirmed, due_at, subject, amount, category, created_at, updated_at)
select f.bank_id, f.case_id, 'manual', 'sar',
       nullif(f.fields->'report.detected_at'->>'value','')::date, true, f.due_at,
       trim(coalesce(f.fields->'subjects[0].first_name'->>'value','') || ' ' || coalesce(f.fields->'subjects[0].last_name'->>'value','')),
       nullif(f.fields->'activity.amount'->>'value','')::numeric,
       '', f.created_at, f.created_at
from (select distinct on (bank_id, case_id) * from filing order by bank_id, case_id, created_at) f
on conflict (bank_id, case_id) do nothing;
update filing f set case_ref = c.id from sar_case c where c.bank_id = f.bank_id and c.case_id = f.case_id and f.case_ref is null;

create table if not exists intake_mapping (
  bank_id     uuid not null references bank(id),
  source      text not null,
  mapping     jsonb not null default '{}'::jsonb,  -- {column header: intake key}
  updated_by  text not null,
  updated_at  timestamptz not null default now(),
  primary key (bank_id, source)
);

create table if not exists connector (
  id            uuid primary key default gen_random_uuid(),
  bank_id       uuid not null references bank(id),
  name          text not null,
  token_sha256  char(64) not null unique,
  token_hint    text not null,                       -- last 4 characters, for the list
  created_by    text not null,
  created_at    timestamptz not null default now(),
  last_used_at  timestamptz,
  revoked_at    timestamptz
);
create unique index if not exists connector_bank_name_uidx on connector(bank_id, name) where revoked_at is null;

-- The tracker. stage is the one place the workflow position is decided.
create or replace view case_tracker as
select t.*,
       (t.due_at is not null and t.due_at < now() and t.stage in ('new','investigating','no_sar_review','drafting','approval')) as overdue,
       (t.stage = 'filed' and t.review_due_at is not null and t.review_due_at < now() + interval '14 days') as review_due
from (
  select c.*, lf.id as filing_id, lf.status as filing_status, lf.bsa_id, lf.type as filing_type,
         -- what the newest draft says, for cases created from a draft rather than an import
         trim(coalesce(lf.fields->'subjects[0].first_name'->>'value','') || ' ' || coalesce(lf.fields->'subjects[0].last_name'->>'value','')) as f_subject,
         nullif(lf.fields->'activity.amount'->>'value','')::numeric as f_amount,
         coalesce(lf.fields->'activity.category'->>'value','') as f_category,
         coalesce(lf.fields->'activity.subtype'->>'value','') as f_subtype,
         case
           when c.status = 'open' and c.assignee is null then 'new'
           when c.status = 'open' then 'investigating'
           when c.status = 'no_sar_review' then 'no_sar_review'
           when c.status = 'no_sar' then 'closed_no_sar'
           when lf.status = 'draft' then 'drafting'
           when lf.status = 'ready' then 'approval'
           when lf.status in ('approved','transmitted') then 'filing'
           when lf.status = 'accepted' then 'filed'
           when lf.status = 'rejected' then 'rejected'
           else 'investigating'
         end as stage
  from sar_case c
  left join lateral (select f.id, f.status, f.bsa_id, f.type, f.fields from filing f where f.case_ref = c.id order by f.created_at desc limit 1) lf on true
) t;

grant select, insert, update on sar_case, intake_mapping, connector to sar_app;
grant select on case_tracker to sar_app;
