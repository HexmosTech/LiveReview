\restrict dbmate

-- Dumped from database version 18.6 (Debian 18.6-1.pgdg13+2)
-- Dumped by pg_dump version 18.6 (Ubuntu 18.6-1.pgdg24.04+2)

SET statement_timeout = 0;
SET lock_timeout = 0;
SET idle_in_transaction_session_timeout = 0;
SET transaction_timeout = 0;
SET client_encoding = 'UTF8';
SET standard_conforming_strings = on;
SELECT pg_catalog.set_config('search_path', '', false);
SET check_function_bodies = false;
SET xmloption = content;
SET client_min_messages = warning;
SET row_security = off;

--
-- Name: SCHEMA public; Type: COMMENT; Schema: -; Owner: -
--

COMMENT ON SCHEMA public IS '';


--
-- Name: pg_trgm; Type: EXTENSION; Schema: -; Owner: -
--

CREATE EXTENSION IF NOT EXISTS pg_trgm WITH SCHEMA public;


--
-- Name: EXTENSION pg_trgm; Type: COMMENT; Schema: -; Owner: -
--

COMMENT ON EXTENSION pg_trgm IS 'text similarity measurement and index searching based on trigrams';


--
-- Name: learning_scope; Type: TYPE; Schema: public; Owner: -
--

CREATE TYPE public.learning_scope AS ENUM (
    'org',
    'repo'
);


--
-- Name: learning_status; Type: TYPE; Schema: public; Owner: -
--

CREATE TYPE public.learning_status AS ENUM (
    'active',
    'archived'
);


--
-- Name: river_job_state; Type: TYPE; Schema: public; Owner: -
--

CREATE TYPE public.river_job_state AS ENUM (
    'available',
    'cancelled',
    'completed',
    'discarded',
    'pending',
    'retryable',
    'running',
    'scheduled'
);


--
-- Name: ai_models_set_updated_at(); Type: FUNCTION; Schema: public; Owner: -
--

CREATE FUNCTION public.ai_models_set_updated_at() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    NEW.updated_at = NOW();
    RETURN NEW;
END;
$$;


--
-- Name: audit_events_append_only(); Type: FUNCTION; Schema: public; Owner: -
--

CREATE FUNCTION public.audit_events_append_only() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    IF TG_OP = 'UPDATE' THEN
        RAISE EXCEPTION 'audit_events is append-only: UPDATE is not permitted';
    END IF;
    IF TG_OP = 'DELETE'
       AND COALESCE(current_setting('app.audit_purge', true), '') <> 'on' THEN
        RAISE EXCEPTION 'audit_events is append-only: DELETE is not permitted';
    END IF;
    RETURN OLD;
END;
$$;


--
-- Name: chat_conversations_search_trigger(); Type: FUNCTION; Schema: public; Owner: -
--

CREATE FUNCTION public.chat_conversations_search_trigger() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
  NEW.search_vector := to_tsvector('english', COALESCE(NEW.title, ''));
  RETURN NEW;
END
$$;


--
-- Name: chat_messages_search_trigger(); Type: FUNCTION; Schema: public; Owner: -
--

CREATE FUNCTION public.chat_messages_search_trigger() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
  NEW.search_vector := to_tsvector('english', COALESCE(NEW.content, ''));
  RETURN NEW;
END
$$;


--
-- Name: create_default_auto_approve_policy(); Type: FUNCTION; Schema: public; Owner: -
--

CREATE FUNCTION public.create_default_auto_approve_policy() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    INSERT INTO auto_approve_policies (org_id) VALUES (NEW.id);
    RETURN NEW;
END;
$$;


--
-- Name: license_seat_assignments_set_updated_at(); Type: FUNCTION; Schema: public; Owner: -
--

CREATE FUNCTION public.license_seat_assignments_set_updated_at() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    NEW.updated_at = NOW();
    RETURN NEW;
END;
$$;


--
-- Name: license_state_set_updated_at(); Type: FUNCTION; Schema: public; Owner: -
--

CREATE FUNCTION public.license_state_set_updated_at() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    NEW.updated_at = now();
    RETURN NEW;
END;
$$;


--
-- Name: log_org_billing_state_change(); Type: FUNCTION; Schema: public; Owner: -
--

CREATE FUNCTION public.log_org_billing_state_change() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
  IF NEW.current_plan_code IS DISTINCT FROM OLD.current_plan_code THEN
    INSERT INTO org_billing_state_audit
      (org_id, old_plan_code, new_plan_code, client_addr, application_name, db_user, backend_pid)
    VALUES
      (NEW.org_id, OLD.current_plan_code, NEW.current_plan_code,
       inet_client_addr(), current_setting('application_name', true),
       current_user, pg_backend_pid());
  END IF;
  RETURN NEW;
END;
$$;


--
-- Name: org_billing_state_set_updated_at(); Type: FUNCTION; Schema: public; Owner: -
--

CREATE FUNCTION public.org_billing_state_set_updated_at() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    NEW.updated_at = NOW();
    RETURN NEW;
END;
$$;


--
-- Name: org_sso_configs_set_updated_at(); Type: FUNCTION; Schema: public; Owner: -
--

CREATE FUNCTION public.org_sso_configs_set_updated_at() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    NEW.updated_at = NOW();
    RETURN NEW;
END;
$$;


--
-- Name: plan_catalog_set_updated_at(); Type: FUNCTION; Schema: public; Owner: -
--

CREATE FUNCTION public.plan_catalog_set_updated_at() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    NEW.updated_at = NOW();
    RETURN NEW;
END;
$$;


--
-- Name: quota_batch_settlements_set_updated_at(); Type: FUNCTION; Schema: public; Owner: -
--

CREATE FUNCTION public.quota_batch_settlements_set_updated_at() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    NEW.updated_at = NOW();
    RETURN NEW;
END;
$$;


--
-- Name: quota_operation_aggregates_set_updated_at(); Type: FUNCTION; Schema: public; Owner: -
--

CREATE FUNCTION public.quota_operation_aggregates_set_updated_at() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    NEW.updated_at = NOW();
    RETURN NEW;
END;
$$;


--
-- Name: quota_policy_catalog_set_updated_at(); Type: FUNCTION; Schema: public; Owner: -
--

CREATE FUNCTION public.quota_policy_catalog_set_updated_at() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    NEW.updated_at = NOW();
    RETURN NEW;
END;
$$;


--
-- Name: river_job_state_in_bitmask(bit, public.river_job_state); Type: FUNCTION; Schema: public; Owner: -
--

CREATE FUNCTION public.river_job_state_in_bitmask(bitmask bit, state public.river_job_state) RETURNS boolean
    LANGUAGE sql IMMUTABLE
    AS $$
    SELECT CASE state
        WHEN 'available' THEN get_bit(bitmask, 7)
        WHEN 'cancelled' THEN get_bit(bitmask, 6)
        WHEN 'completed' THEN get_bit(bitmask, 5)
        WHEN 'discarded' THEN get_bit(bitmask, 4)
        WHEN 'pending'   THEN get_bit(bitmask, 3)
        WHEN 'retryable' THEN get_bit(bitmask, 2)
        WHEN 'running'   THEN get_bit(bitmask, 1)
        WHEN 'scheduled' THEN get_bit(bitmask, 0)
        ELSE 0
    END = 1;
$$;


--
-- Name: scan_certificates_append_only(); Type: FUNCTION; Schema: public; Owner: -
--

CREATE FUNCTION public.scan_certificates_append_only() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    RAISE EXCEPTION 'scan_certificates is append-only';
END;
$$;


--
-- Name: security_finding_triage_append_only(); Type: FUNCTION; Schema: public; Owner: -
--

CREATE FUNCTION public.security_finding_triage_append_only() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    RAISE EXCEPTION 'security_finding_triage is append-only';
END;
$$;


--
-- Name: set_sso_identities_updated_at(); Type: FUNCTION; Schema: public; Owner: -
--

CREATE FUNCTION public.set_sso_identities_updated_at() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    NEW.updated_at = NOW();
    RETURN NEW;
END;
$$;


--
-- Name: trial_eligibility_set_updated_at(); Type: FUNCTION; Schema: public; Owner: -
--

CREATE FUNCTION public.trial_eligibility_set_updated_at() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
	NEW.updated_at = NOW();
	RETURN NEW;
END;
$$;


SET default_tablespace = '';

SET default_table_access_method = heap;

--
-- Name: ai_comments; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.ai_comments (
    id bigint NOT NULL,
    review_id bigint NOT NULL,
    comment_type character varying(50) NOT NULL,
    content jsonb NOT NULL,
    file_path text,
    line_number integer,
    created_at timestamp with time zone DEFAULT now(),
    org_id bigint DEFAULT 1 NOT NULL,
    CONSTRAINT ai_comments_type_check CHECK (((comment_type)::text = ANY (ARRAY[('summary'::character varying)::text, ('line_comment'::character varying)::text, ('suggestion'::character varying)::text, ('general'::character varying)::text, ('file_comment'::character varying)::text])))
);


--
-- Name: ai_comments_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.ai_comments_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: ai_comments_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.ai_comments_id_seq OWNED BY public.ai_comments.id;


--
-- Name: ai_connectors; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.ai_connectors (
    id integer NOT NULL,
    provider_name character varying(64) NOT NULL,
    api_key text NOT NULL,
    display_order integer DEFAULT 0 NOT NULL,
    created_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP,
    updated_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP,
    connector_name character varying(128),
    base_url text,
    selected_model text,
    org_id bigint DEFAULT 1 NOT NULL,
    gcp_project_id text,
    gcp_location text,
    role character varying(32) DEFAULT 'leader'::character varying NOT NULL,
    aws_access_key_id text,
    aws_region text,
    CONSTRAINT ai_connectors_role_check CHECK (((role)::text = ANY (ARRAY[('leader'::character varying)::text, ('helper'::character varying)::text])))
);


--
-- Name: COLUMN ai_connectors.connector_name; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.ai_connectors.connector_name IS 'A user-friendly name for the connector';


--
-- Name: ai_connectors_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.ai_connectors_id_seq
    AS integer
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: ai_connectors_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.ai_connectors_id_seq OWNED BY public.ai_connectors.id;


--
-- Name: ai_models; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.ai_models (
    id integer NOT NULL,
    model_id character varying(255) NOT NULL,
    provider character varying(50) NOT NULL,
    name character varying(255) NOT NULL,
    is_active boolean DEFAULT true,
    is_default boolean DEFAULT false,
    metadata jsonb,
    created_at timestamp without time zone DEFAULT now(),
    updated_at timestamp without time zone DEFAULT now()
);


--
-- Name: ai_models_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.ai_models_id_seq
    AS integer
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: ai_models_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.ai_models_id_seq OWNED BY public.ai_models.id;


--
-- Name: api_keys; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.api_keys (
    id bigint NOT NULL,
    user_id bigint NOT NULL,
    org_id bigint NOT NULL,
    key_hash character varying(128) NOT NULL,
    key_prefix character varying(16) NOT NULL,
    label character varying(255) NOT NULL,
    scopes jsonb DEFAULT '[]'::jsonb,
    last_used_at timestamp without time zone,
    created_at timestamp without time zone DEFAULT now() NOT NULL,
    expires_at timestamp without time zone,
    revoked_at timestamp without time zone,
    kind character varying(20) DEFAULT 'standard'::character varying NOT NULL,
    CONSTRAINT chk_api_keys_kind CHECK (((kind)::text = ANY (ARRAY[('standard'::character varying)::text, ('audit_reader'::character varying)::text]))),
    CONSTRAINT valid_expiry CHECK (((expires_at IS NULL) OR (expires_at > created_at)))
);


--
-- Name: TABLE api_keys; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON TABLE public.api_keys IS 'Personal API keys for programmatic access';


--
-- Name: COLUMN api_keys.key_hash; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.api_keys.key_hash IS 'SHA-256 hash of the API key';


--
-- Name: COLUMN api_keys.key_prefix; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.api_keys.key_prefix IS 'First 8 chars of the key for display purposes';


--
-- Name: COLUMN api_keys.label; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.api_keys.label IS 'User-provided label for the key';


--
-- Name: COLUMN api_keys.scopes; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.api_keys.scopes IS 'JSON array of scope strings (e.g., ["read", "write"])';


--
-- Name: COLUMN api_keys.last_used_at; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.api_keys.last_used_at IS 'Timestamp of last successful authentication';


--
-- Name: api_keys_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.api_keys_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: api_keys_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.api_keys_id_seq OWNED BY public.api_keys.id;


--
-- Name: appsumo_deliveries; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.appsumo_deliveries (
    id bigint NOT NULL,
    kind text NOT NULL,
    received_at timestamp with time zone DEFAULT now() NOT NULL,
    http_status integer NOT NULL,
    result text NOT NULL,
    error_message text,
    license_key uuid,
    event text,
    test boolean,
    raw_body text,
    details jsonb DEFAULT '{}'::jsonb NOT NULL,
    CONSTRAINT appsumo_deliveries_kind_check CHECK ((kind = ANY (ARRAY['webhook'::text, 'oauth'::text])))
);


--
-- Name: appsumo_deliveries_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.appsumo_deliveries_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: appsumo_deliveries_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.appsumo_deliveries_id_seq OWNED BY public.appsumo_deliveries.id;


--
-- Name: appsumo_licenses; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.appsumo_licenses (
    license_key uuid NOT NULL,
    tier integer,
    status text NOT NULL,
    org_id bigint,
    superseded_by uuid,
    prev_license_key uuid,
    change_plan_url text,
    last_event_created_at bigint DEFAULT 0 NOT NULL,
    last_event_rank smallint DEFAULT '-1'::integer NOT NULL,
    claimed_by_user_id bigint,
    claimed_at timestamp with time zone,
    source text NOT NULL,
    test boolean DEFAULT false NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    released_org_id bigint,
    CONSTRAINT appsumo_licenses_source_check CHECK ((source = ANY (ARRAY['webhook'::text, 'oauth'::text]))),
    CONSTRAINT appsumo_licenses_status_check CHECK ((status = ANY (ARRAY['inactive'::text, 'active'::text, 'deactivated'::text])))
);


--
-- Name: appsumo_redemptions; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.appsumo_redemptions (
    token_hash text NOT NULL,
    license_key uuid NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    consumed_at timestamp with time zone,
    consumed_by_user_id bigint,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);


--
-- Name: appsumo_webhook_events; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.appsumo_webhook_events (
    id bigint NOT NULL,
    license_key uuid NOT NULL,
    event text NOT NULL,
    created_at_ms bigint NOT NULL,
    tier integer,
    test boolean DEFAULT false NOT NULL,
    parent_license_key uuid,
    applied boolean DEFAULT false NOT NULL,
    outcome text NOT NULL,
    payload jsonb DEFAULT '{}'::jsonb NOT NULL,
    received_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT appsumo_webhook_events_outcome_check CHECK ((outcome = ANY (ARRAY['applied'::text, 'duplicate'::text, 'stale'::text, 'test'::text, 'addon_ignored'::text, 'error'::text])))
);


--
-- Name: appsumo_webhook_events_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.appsumo_webhook_events_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: appsumo_webhook_events_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.appsumo_webhook_events_id_seq OWNED BY public.appsumo_webhook_events.id;


--
-- Name: audit_archives; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.audit_archives (
    org_id bigint NOT NULL,
    month text NOT NULL,
    object_key text NOT NULL,
    row_count bigint NOT NULL,
    sha256 text NOT NULL,
    archived_at timestamp with time zone DEFAULT now() NOT NULL
);


--
-- Name: audit_events; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.audit_events (
    id bigint NOT NULL,
    occurred_at timestamp with time zone DEFAULT now() NOT NULL,
    org_id bigint NOT NULL,
    actor_user_id bigint,
    actor_email text,
    actor_name text,
    actor_kind text DEFAULT 'system'::text NOT NULL,
    actor_capacity text DEFAULT 'member'::text NOT NULL,
    auth_method text,
    api_key_id bigint,
    action text NOT NULL,
    category text NOT NULL,
    resource_type text,
    resource_id text,
    outcome text DEFAULT 'success'::text NOT NULL,
    status_code integer,
    severity text DEFAULT 'info'::text NOT NULL,
    ip inet,
    user_agent text,
    request_id text,
    method text,
    path text,
    details jsonb DEFAULT '{}'::jsonb NOT NULL,
    source text DEFAULT 'api'::text NOT NULL,
    legacy_id bigint,
    seq bigint,
    prev_hash text,
    hash text
)
PARTITION BY RANGE (occurred_at);


--
-- Name: audit_events_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.audit_events_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: audit_events_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.audit_events_id_seq OWNED BY public.audit_events.id;


--
-- Name: audit_events_2026_10; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.audit_events_2026_10 (
    id bigint DEFAULT nextval('public.audit_events_id_seq'::regclass) CONSTRAINT audit_events_id_not_null NOT NULL,
    occurred_at timestamp with time zone DEFAULT now() CONSTRAINT audit_events_occurred_at_not_null NOT NULL,
    org_id bigint CONSTRAINT audit_events_org_id_not_null NOT NULL,
    actor_user_id bigint,
    actor_email text,
    actor_name text,
    actor_kind text DEFAULT 'system'::text CONSTRAINT audit_events_actor_kind_not_null NOT NULL,
    actor_capacity text DEFAULT 'member'::text CONSTRAINT audit_events_actor_capacity_not_null NOT NULL,
    auth_method text,
    api_key_id bigint,
    action text CONSTRAINT audit_events_action_not_null NOT NULL,
    category text CONSTRAINT audit_events_category_not_null NOT NULL,
    resource_type text,
    resource_id text,
    outcome text DEFAULT 'success'::text CONSTRAINT audit_events_outcome_not_null NOT NULL,
    status_code integer,
    severity text DEFAULT 'info'::text CONSTRAINT audit_events_severity_not_null NOT NULL,
    ip inet,
    user_agent text,
    request_id text,
    method text,
    path text,
    details jsonb DEFAULT '{}'::jsonb CONSTRAINT audit_events_details_not_null NOT NULL,
    source text DEFAULT 'api'::text CONSTRAINT audit_events_source_not_null NOT NULL,
    legacy_id bigint,
    seq bigint,
    prev_hash text,
    hash text
);


--
-- Name: audit_events_2026_11; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.audit_events_2026_11 (
    id bigint DEFAULT nextval('public.audit_events_id_seq'::regclass) CONSTRAINT audit_events_id_not_null NOT NULL,
    occurred_at timestamp with time zone DEFAULT now() CONSTRAINT audit_events_occurred_at_not_null NOT NULL,
    org_id bigint CONSTRAINT audit_events_org_id_not_null NOT NULL,
    actor_user_id bigint,
    actor_email text,
    actor_name text,
    actor_kind text DEFAULT 'system'::text CONSTRAINT audit_events_actor_kind_not_null NOT NULL,
    actor_capacity text DEFAULT 'member'::text CONSTRAINT audit_events_actor_capacity_not_null NOT NULL,
    auth_method text,
    api_key_id bigint,
    action text CONSTRAINT audit_events_action_not_null NOT NULL,
    category text CONSTRAINT audit_events_category_not_null NOT NULL,
    resource_type text,
    resource_id text,
    outcome text DEFAULT 'success'::text CONSTRAINT audit_events_outcome_not_null NOT NULL,
    status_code integer,
    severity text DEFAULT 'info'::text CONSTRAINT audit_events_severity_not_null NOT NULL,
    ip inet,
    user_agent text,
    request_id text,
    method text,
    path text,
    details jsonb DEFAULT '{}'::jsonb CONSTRAINT audit_events_details_not_null NOT NULL,
    source text DEFAULT 'api'::text CONSTRAINT audit_events_source_not_null NOT NULL,
    legacy_id bigint,
    seq bigint,
    prev_hash text,
    hash text
);


--
-- Name: audit_events_2026_12; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.audit_events_2026_12 (
    id bigint DEFAULT nextval('public.audit_events_id_seq'::regclass) CONSTRAINT audit_events_id_not_null NOT NULL,
    occurred_at timestamp with time zone DEFAULT now() CONSTRAINT audit_events_occurred_at_not_null NOT NULL,
    org_id bigint CONSTRAINT audit_events_org_id_not_null NOT NULL,
    actor_user_id bigint,
    actor_email text,
    actor_name text,
    actor_kind text DEFAULT 'system'::text CONSTRAINT audit_events_actor_kind_not_null NOT NULL,
    actor_capacity text DEFAULT 'member'::text CONSTRAINT audit_events_actor_capacity_not_null NOT NULL,
    auth_method text,
    api_key_id bigint,
    action text CONSTRAINT audit_events_action_not_null NOT NULL,
    category text CONSTRAINT audit_events_category_not_null NOT NULL,
    resource_type text,
    resource_id text,
    outcome text DEFAULT 'success'::text CONSTRAINT audit_events_outcome_not_null NOT NULL,
    status_code integer,
    severity text DEFAULT 'info'::text CONSTRAINT audit_events_severity_not_null NOT NULL,
    ip inet,
    user_agent text,
    request_id text,
    method text,
    path text,
    details jsonb DEFAULT '{}'::jsonb CONSTRAINT audit_events_details_not_null NOT NULL,
    source text DEFAULT 'api'::text CONSTRAINT audit_events_source_not_null NOT NULL,
    legacy_id bigint,
    seq bigint,
    prev_hash text,
    hash text
);


--
-- Name: audit_events_2027_01; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.audit_events_2027_01 (
    id bigint DEFAULT nextval('public.audit_events_id_seq'::regclass) CONSTRAINT audit_events_id_not_null NOT NULL,
    occurred_at timestamp with time zone DEFAULT now() CONSTRAINT audit_events_occurred_at_not_null NOT NULL,
    org_id bigint CONSTRAINT audit_events_org_id_not_null NOT NULL,
    actor_user_id bigint,
    actor_email text,
    actor_name text,
    actor_kind text DEFAULT 'system'::text CONSTRAINT audit_events_actor_kind_not_null NOT NULL,
    actor_capacity text DEFAULT 'member'::text CONSTRAINT audit_events_actor_capacity_not_null NOT NULL,
    auth_method text,
    api_key_id bigint,
    action text CONSTRAINT audit_events_action_not_null NOT NULL,
    category text CONSTRAINT audit_events_category_not_null NOT NULL,
    resource_type text,
    resource_id text,
    outcome text DEFAULT 'success'::text CONSTRAINT audit_events_outcome_not_null NOT NULL,
    status_code integer,
    severity text DEFAULT 'info'::text CONSTRAINT audit_events_severity_not_null NOT NULL,
    ip inet,
    user_agent text,
    request_id text,
    method text,
    path text,
    details jsonb DEFAULT '{}'::jsonb CONSTRAINT audit_events_details_not_null NOT NULL,
    source text DEFAULT 'api'::text CONSTRAINT audit_events_source_not_null NOT NULL,
    legacy_id bigint,
    seq bigint,
    prev_hash text,
    hash text
);


--
-- Name: audit_events_2027_02; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.audit_events_2027_02 (
    id bigint DEFAULT nextval('public.audit_events_id_seq'::regclass) CONSTRAINT audit_events_id_not_null NOT NULL,
    occurred_at timestamp with time zone DEFAULT now() CONSTRAINT audit_events_occurred_at_not_null NOT NULL,
    org_id bigint CONSTRAINT audit_events_org_id_not_null NOT NULL,
    actor_user_id bigint,
    actor_email text,
    actor_name text,
    actor_kind text DEFAULT 'system'::text CONSTRAINT audit_events_actor_kind_not_null NOT NULL,
    actor_capacity text DEFAULT 'member'::text CONSTRAINT audit_events_actor_capacity_not_null NOT NULL,
    auth_method text,
    api_key_id bigint,
    action text CONSTRAINT audit_events_action_not_null NOT NULL,
    category text CONSTRAINT audit_events_category_not_null NOT NULL,
    resource_type text,
    resource_id text,
    outcome text DEFAULT 'success'::text CONSTRAINT audit_events_outcome_not_null NOT NULL,
    status_code integer,
    severity text DEFAULT 'info'::text CONSTRAINT audit_events_severity_not_null NOT NULL,
    ip inet,
    user_agent text,
    request_id text,
    method text,
    path text,
    details jsonb DEFAULT '{}'::jsonb CONSTRAINT audit_events_details_not_null NOT NULL,
    source text DEFAULT 'api'::text CONSTRAINT audit_events_source_not_null NOT NULL,
    legacy_id bigint,
    seq bigint,
    prev_hash text,
    hash text
);


--
-- Name: audit_events_2027_03; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.audit_events_2027_03 (
    id bigint DEFAULT nextval('public.audit_events_id_seq'::regclass) CONSTRAINT audit_events_id_not_null NOT NULL,
    occurred_at timestamp with time zone DEFAULT now() CONSTRAINT audit_events_occurred_at_not_null NOT NULL,
    org_id bigint CONSTRAINT audit_events_org_id_not_null NOT NULL,
    actor_user_id bigint,
    actor_email text,
    actor_name text,
    actor_kind text DEFAULT 'system'::text CONSTRAINT audit_events_actor_kind_not_null NOT NULL,
    actor_capacity text DEFAULT 'member'::text CONSTRAINT audit_events_actor_capacity_not_null NOT NULL,
    auth_method text,
    api_key_id bigint,
    action text CONSTRAINT audit_events_action_not_null NOT NULL,
    category text CONSTRAINT audit_events_category_not_null NOT NULL,
    resource_type text,
    resource_id text,
    outcome text DEFAULT 'success'::text CONSTRAINT audit_events_outcome_not_null NOT NULL,
    status_code integer,
    severity text DEFAULT 'info'::text CONSTRAINT audit_events_severity_not_null NOT NULL,
    ip inet,
    user_agent text,
    request_id text,
    method text,
    path text,
    details jsonb DEFAULT '{}'::jsonb CONSTRAINT audit_events_details_not_null NOT NULL,
    source text DEFAULT 'api'::text CONSTRAINT audit_events_source_not_null NOT NULL,
    legacy_id bigint,
    seq bigint,
    prev_hash text,
    hash text
);


--
-- Name: audit_events_2027_04; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.audit_events_2027_04 (
    id bigint DEFAULT nextval('public.audit_events_id_seq'::regclass) CONSTRAINT audit_events_id_not_null NOT NULL,
    occurred_at timestamp with time zone DEFAULT now() CONSTRAINT audit_events_occurred_at_not_null NOT NULL,
    org_id bigint CONSTRAINT audit_events_org_id_not_null NOT NULL,
    actor_user_id bigint,
    actor_email text,
    actor_name text,
    actor_kind text DEFAULT 'system'::text CONSTRAINT audit_events_actor_kind_not_null NOT NULL,
    actor_capacity text DEFAULT 'member'::text CONSTRAINT audit_events_actor_capacity_not_null NOT NULL,
    auth_method text,
    api_key_id bigint,
    action text CONSTRAINT audit_events_action_not_null NOT NULL,
    category text CONSTRAINT audit_events_category_not_null NOT NULL,
    resource_type text,
    resource_id text,
    outcome text DEFAULT 'success'::text CONSTRAINT audit_events_outcome_not_null NOT NULL,
    status_code integer,
    severity text DEFAULT 'info'::text CONSTRAINT audit_events_severity_not_null NOT NULL,
    ip inet,
    user_agent text,
    request_id text,
    method text,
    path text,
    details jsonb DEFAULT '{}'::jsonb CONSTRAINT audit_events_details_not_null NOT NULL,
    source text DEFAULT 'api'::text CONSTRAINT audit_events_source_not_null NOT NULL,
    legacy_id bigint,
    seq bigint,
    prev_hash text,
    hash text
);


--
-- Name: audit_events_2027_05; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.audit_events_2027_05 (
    id bigint DEFAULT nextval('public.audit_events_id_seq'::regclass) CONSTRAINT audit_events_id_not_null NOT NULL,
    occurred_at timestamp with time zone DEFAULT now() CONSTRAINT audit_events_occurred_at_not_null NOT NULL,
    org_id bigint CONSTRAINT audit_events_org_id_not_null NOT NULL,
    actor_user_id bigint,
    actor_email text,
    actor_name text,
    actor_kind text DEFAULT 'system'::text CONSTRAINT audit_events_actor_kind_not_null NOT NULL,
    actor_capacity text DEFAULT 'member'::text CONSTRAINT audit_events_actor_capacity_not_null NOT NULL,
    auth_method text,
    api_key_id bigint,
    action text CONSTRAINT audit_events_action_not_null NOT NULL,
    category text CONSTRAINT audit_events_category_not_null NOT NULL,
    resource_type text,
    resource_id text,
    outcome text DEFAULT 'success'::text CONSTRAINT audit_events_outcome_not_null NOT NULL,
    status_code integer,
    severity text DEFAULT 'info'::text CONSTRAINT audit_events_severity_not_null NOT NULL,
    ip inet,
    user_agent text,
    request_id text,
    method text,
    path text,
    details jsonb DEFAULT '{}'::jsonb CONSTRAINT audit_events_details_not_null NOT NULL,
    source text DEFAULT 'api'::text CONSTRAINT audit_events_source_not_null NOT NULL,
    legacy_id bigint,
    seq bigint,
    prev_hash text,
    hash text
);


--
-- Name: audit_events_2027_06; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.audit_events_2027_06 (
    id bigint DEFAULT nextval('public.audit_events_id_seq'::regclass) CONSTRAINT audit_events_id_not_null NOT NULL,
    occurred_at timestamp with time zone DEFAULT now() CONSTRAINT audit_events_occurred_at_not_null NOT NULL,
    org_id bigint CONSTRAINT audit_events_org_id_not_null NOT NULL,
    actor_user_id bigint,
    actor_email text,
    actor_name text,
    actor_kind text DEFAULT 'system'::text CONSTRAINT audit_events_actor_kind_not_null NOT NULL,
    actor_capacity text DEFAULT 'member'::text CONSTRAINT audit_events_actor_capacity_not_null NOT NULL,
    auth_method text,
    api_key_id bigint,
    action text CONSTRAINT audit_events_action_not_null NOT NULL,
    category text CONSTRAINT audit_events_category_not_null NOT NULL,
    resource_type text,
    resource_id text,
    outcome text DEFAULT 'success'::text CONSTRAINT audit_events_outcome_not_null NOT NULL,
    status_code integer,
    severity text DEFAULT 'info'::text CONSTRAINT audit_events_severity_not_null NOT NULL,
    ip inet,
    user_agent text,
    request_id text,
    method text,
    path text,
    details jsonb DEFAULT '{}'::jsonb CONSTRAINT audit_events_details_not_null NOT NULL,
    source text DEFAULT 'api'::text CONSTRAINT audit_events_source_not_null NOT NULL,
    legacy_id bigint,
    seq bigint,
    prev_hash text,
    hash text
);


--
-- Name: audit_events_2027_07; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.audit_events_2027_07 (
    id bigint DEFAULT nextval('public.audit_events_id_seq'::regclass) CONSTRAINT audit_events_id_not_null NOT NULL,
    occurred_at timestamp with time zone DEFAULT now() CONSTRAINT audit_events_occurred_at_not_null NOT NULL,
    org_id bigint CONSTRAINT audit_events_org_id_not_null NOT NULL,
    actor_user_id bigint,
    actor_email text,
    actor_name text,
    actor_kind text DEFAULT 'system'::text CONSTRAINT audit_events_actor_kind_not_null NOT NULL,
    actor_capacity text DEFAULT 'member'::text CONSTRAINT audit_events_actor_capacity_not_null NOT NULL,
    auth_method text,
    api_key_id bigint,
    action text CONSTRAINT audit_events_action_not_null NOT NULL,
    category text CONSTRAINT audit_events_category_not_null NOT NULL,
    resource_type text,
    resource_id text,
    outcome text DEFAULT 'success'::text CONSTRAINT audit_events_outcome_not_null NOT NULL,
    status_code integer,
    severity text DEFAULT 'info'::text CONSTRAINT audit_events_severity_not_null NOT NULL,
    ip inet,
    user_agent text,
    request_id text,
    method text,
    path text,
    details jsonb DEFAULT '{}'::jsonb CONSTRAINT audit_events_details_not_null NOT NULL,
    source text DEFAULT 'api'::text CONSTRAINT audit_events_source_not_null NOT NULL,
    legacy_id bigint,
    seq bigint,
    prev_hash text,
    hash text
);


--
-- Name: audit_events_2027_08; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.audit_events_2027_08 (
    id bigint DEFAULT nextval('public.audit_events_id_seq'::regclass) CONSTRAINT audit_events_id_not_null NOT NULL,
    occurred_at timestamp with time zone DEFAULT now() CONSTRAINT audit_events_occurred_at_not_null NOT NULL,
    org_id bigint CONSTRAINT audit_events_org_id_not_null NOT NULL,
    actor_user_id bigint,
    actor_email text,
    actor_name text,
    actor_kind text DEFAULT 'system'::text CONSTRAINT audit_events_actor_kind_not_null NOT NULL,
    actor_capacity text DEFAULT 'member'::text CONSTRAINT audit_events_actor_capacity_not_null NOT NULL,
    auth_method text,
    api_key_id bigint,
    action text CONSTRAINT audit_events_action_not_null NOT NULL,
    category text CONSTRAINT audit_events_category_not_null NOT NULL,
    resource_type text,
    resource_id text,
    outcome text DEFAULT 'success'::text CONSTRAINT audit_events_outcome_not_null NOT NULL,
    status_code integer,
    severity text DEFAULT 'info'::text CONSTRAINT audit_events_severity_not_null NOT NULL,
    ip inet,
    user_agent text,
    request_id text,
    method text,
    path text,
    details jsonb DEFAULT '{}'::jsonb CONSTRAINT audit_events_details_not_null NOT NULL,
    source text DEFAULT 'api'::text CONSTRAINT audit_events_source_not_null NOT NULL,
    legacy_id bigint,
    seq bigint,
    prev_hash text,
    hash text
);


--
-- Name: audit_events_2027_09; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.audit_events_2027_09 (
    id bigint DEFAULT nextval('public.audit_events_id_seq'::regclass) CONSTRAINT audit_events_id_not_null NOT NULL,
    occurred_at timestamp with time zone DEFAULT now() CONSTRAINT audit_events_occurred_at_not_null NOT NULL,
    org_id bigint CONSTRAINT audit_events_org_id_not_null NOT NULL,
    actor_user_id bigint,
    actor_email text,
    actor_name text,
    actor_kind text DEFAULT 'system'::text CONSTRAINT audit_events_actor_kind_not_null NOT NULL,
    actor_capacity text DEFAULT 'member'::text CONSTRAINT audit_events_actor_capacity_not_null NOT NULL,
    auth_method text,
    api_key_id bigint,
    action text CONSTRAINT audit_events_action_not_null NOT NULL,
    category text CONSTRAINT audit_events_category_not_null NOT NULL,
    resource_type text,
    resource_id text,
    outcome text DEFAULT 'success'::text CONSTRAINT audit_events_outcome_not_null NOT NULL,
    status_code integer,
    severity text DEFAULT 'info'::text CONSTRAINT audit_events_severity_not_null NOT NULL,
    ip inet,
    user_agent text,
    request_id text,
    method text,
    path text,
    details jsonb DEFAULT '{}'::jsonb CONSTRAINT audit_events_details_not_null NOT NULL,
    source text DEFAULT 'api'::text CONSTRAINT audit_events_source_not_null NOT NULL,
    legacy_id bigint,
    seq bigint,
    prev_hash text,
    hash text
);


--
-- Name: audit_events_2027_10; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.audit_events_2027_10 (
    id bigint DEFAULT nextval('public.audit_events_id_seq'::regclass) CONSTRAINT audit_events_id_not_null NOT NULL,
    occurred_at timestamp with time zone DEFAULT now() CONSTRAINT audit_events_occurred_at_not_null NOT NULL,
    org_id bigint CONSTRAINT audit_events_org_id_not_null NOT NULL,
    actor_user_id bigint,
    actor_email text,
    actor_name text,
    actor_kind text DEFAULT 'system'::text CONSTRAINT audit_events_actor_kind_not_null NOT NULL,
    actor_capacity text DEFAULT 'member'::text CONSTRAINT audit_events_actor_capacity_not_null NOT NULL,
    auth_method text,
    api_key_id bigint,
    action text CONSTRAINT audit_events_action_not_null NOT NULL,
    category text CONSTRAINT audit_events_category_not_null NOT NULL,
    resource_type text,
    resource_id text,
    outcome text DEFAULT 'success'::text CONSTRAINT audit_events_outcome_not_null NOT NULL,
    status_code integer,
    severity text DEFAULT 'info'::text CONSTRAINT audit_events_severity_not_null NOT NULL,
    ip inet,
    user_agent text,
    request_id text,
    method text,
    path text,
    details jsonb DEFAULT '{}'::jsonb CONSTRAINT audit_events_details_not_null NOT NULL,
    source text DEFAULT 'api'::text CONSTRAINT audit_events_source_not_null NOT NULL,
    legacy_id bigint,
    seq bigint,
    prev_hash text,
    hash text
);


--
-- Name: audit_events_2027_11; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.audit_events_2027_11 (
    id bigint DEFAULT nextval('public.audit_events_id_seq'::regclass) CONSTRAINT audit_events_id_not_null NOT NULL,
    occurred_at timestamp with time zone DEFAULT now() CONSTRAINT audit_events_occurred_at_not_null NOT NULL,
    org_id bigint CONSTRAINT audit_events_org_id_not_null NOT NULL,
    actor_user_id bigint,
    actor_email text,
    actor_name text,
    actor_kind text DEFAULT 'system'::text CONSTRAINT audit_events_actor_kind_not_null NOT NULL,
    actor_capacity text DEFAULT 'member'::text CONSTRAINT audit_events_actor_capacity_not_null NOT NULL,
    auth_method text,
    api_key_id bigint,
    action text CONSTRAINT audit_events_action_not_null NOT NULL,
    category text CONSTRAINT audit_events_category_not_null NOT NULL,
    resource_type text,
    resource_id text,
    outcome text DEFAULT 'success'::text CONSTRAINT audit_events_outcome_not_null NOT NULL,
    status_code integer,
    severity text DEFAULT 'info'::text CONSTRAINT audit_events_severity_not_null NOT NULL,
    ip inet,
    user_agent text,
    request_id text,
    method text,
    path text,
    details jsonb DEFAULT '{}'::jsonb CONSTRAINT audit_events_details_not_null NOT NULL,
    source text DEFAULT 'api'::text CONSTRAINT audit_events_source_not_null NOT NULL,
    legacy_id bigint,
    seq bigint,
    prev_hash text,
    hash text
);


--
-- Name: audit_events_2027_12; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.audit_events_2027_12 (
    id bigint DEFAULT nextval('public.audit_events_id_seq'::regclass) CONSTRAINT audit_events_id_not_null NOT NULL,
    occurred_at timestamp with time zone DEFAULT now() CONSTRAINT audit_events_occurred_at_not_null NOT NULL,
    org_id bigint CONSTRAINT audit_events_org_id_not_null NOT NULL,
    actor_user_id bigint,
    actor_email text,
    actor_name text,
    actor_kind text DEFAULT 'system'::text CONSTRAINT audit_events_actor_kind_not_null NOT NULL,
    actor_capacity text DEFAULT 'member'::text CONSTRAINT audit_events_actor_capacity_not_null NOT NULL,
    auth_method text,
    api_key_id bigint,
    action text CONSTRAINT audit_events_action_not_null NOT NULL,
    category text CONSTRAINT audit_events_category_not_null NOT NULL,
    resource_type text,
    resource_id text,
    outcome text DEFAULT 'success'::text CONSTRAINT audit_events_outcome_not_null NOT NULL,
    status_code integer,
    severity text DEFAULT 'info'::text CONSTRAINT audit_events_severity_not_null NOT NULL,
    ip inet,
    user_agent text,
    request_id text,
    method text,
    path text,
    details jsonb DEFAULT '{}'::jsonb CONSTRAINT audit_events_details_not_null NOT NULL,
    source text DEFAULT 'api'::text CONSTRAINT audit_events_source_not_null NOT NULL,
    legacy_id bigint,
    seq bigint,
    prev_hash text,
    hash text
);


--
-- Name: audit_events_2028_01; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.audit_events_2028_01 (
    id bigint DEFAULT nextval('public.audit_events_id_seq'::regclass) CONSTRAINT audit_events_id_not_null NOT NULL,
    occurred_at timestamp with time zone DEFAULT now() CONSTRAINT audit_events_occurred_at_not_null NOT NULL,
    org_id bigint CONSTRAINT audit_events_org_id_not_null NOT NULL,
    actor_user_id bigint,
    actor_email text,
    actor_name text,
    actor_kind text DEFAULT 'system'::text CONSTRAINT audit_events_actor_kind_not_null NOT NULL,
    actor_capacity text DEFAULT 'member'::text CONSTRAINT audit_events_actor_capacity_not_null NOT NULL,
    auth_method text,
    api_key_id bigint,
    action text CONSTRAINT audit_events_action_not_null NOT NULL,
    category text CONSTRAINT audit_events_category_not_null NOT NULL,
    resource_type text,
    resource_id text,
    outcome text DEFAULT 'success'::text CONSTRAINT audit_events_outcome_not_null NOT NULL,
    status_code integer,
    severity text DEFAULT 'info'::text CONSTRAINT audit_events_severity_not_null NOT NULL,
    ip inet,
    user_agent text,
    request_id text,
    method text,
    path text,
    details jsonb DEFAULT '{}'::jsonb CONSTRAINT audit_events_details_not_null NOT NULL,
    source text DEFAULT 'api'::text CONSTRAINT audit_events_source_not_null NOT NULL,
    legacy_id bigint,
    seq bigint,
    prev_hash text,
    hash text
);


--
-- Name: audit_events_default; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.audit_events_default (
    id bigint DEFAULT nextval('public.audit_events_id_seq'::regclass) CONSTRAINT audit_events_id_not_null NOT NULL,
    occurred_at timestamp with time zone DEFAULT now() CONSTRAINT audit_events_occurred_at_not_null NOT NULL,
    org_id bigint CONSTRAINT audit_events_org_id_not_null NOT NULL,
    actor_user_id bigint,
    actor_email text,
    actor_name text,
    actor_kind text DEFAULT 'system'::text CONSTRAINT audit_events_actor_kind_not_null NOT NULL,
    actor_capacity text DEFAULT 'member'::text CONSTRAINT audit_events_actor_capacity_not_null NOT NULL,
    auth_method text,
    api_key_id bigint,
    action text CONSTRAINT audit_events_action_not_null NOT NULL,
    category text CONSTRAINT audit_events_category_not_null NOT NULL,
    resource_type text,
    resource_id text,
    outcome text DEFAULT 'success'::text CONSTRAINT audit_events_outcome_not_null NOT NULL,
    status_code integer,
    severity text DEFAULT 'info'::text CONSTRAINT audit_events_severity_not_null NOT NULL,
    ip inet,
    user_agent text,
    request_id text,
    method text,
    path text,
    details jsonb DEFAULT '{}'::jsonb CONSTRAINT audit_events_details_not_null NOT NULL,
    source text DEFAULT 'api'::text CONSTRAINT audit_events_source_not_null NOT NULL,
    legacy_id bigint,
    seq bigint,
    prev_hash text,
    hash text
);


--
-- Name: auth_tokens; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.auth_tokens (
    id bigint NOT NULL,
    user_id bigint NOT NULL,
    token_hash character varying(255) NOT NULL,
    token_type character varying(20) NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    last_used_at timestamp with time zone DEFAULT now() NOT NULL,
    user_agent text,
    ip_address inet,
    permissions jsonb DEFAULT '{}'::jsonb,
    rate_limit_requests_per_hour integer DEFAULT 1000,
    last_rate_limit_reset timestamp with time zone DEFAULT now(),
    requests_this_hour integer DEFAULT 0,
    revoked_at timestamp with time zone,
    is_active boolean DEFAULT true NOT NULL,
    CONSTRAINT auth_tokens_token_type_check CHECK (((token_type)::text = ANY (ARRAY[('session'::character varying)::text, ('refresh'::character varying)::text, ('api_key'::character varying)::text])))
);


--
-- Name: auth_tokens_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.auth_tokens_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: auth_tokens_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.auth_tokens_id_seq OWNED BY public.auth_tokens.id;


--
-- Name: auto_approve_policies; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.auto_approve_policies (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    repository_id bigint,
    mode text DEFAULT 'custom'::text NOT NULL,
    min_author_level integer DEFAULT 1 NOT NULL,
    eligibility_whitelist_user_ids bigint[] DEFAULT '{}'::bigint[] NOT NULL,
    risk_threshold_percentile integer DEFAULT 20 NOT NULL,
    require_llm_confidence integer DEFAULT 8 NOT NULL,
    blocking_ruleset_ids bigint[] DEFAULT '{}'::bigint[] NOT NULL,
    landing_delay_seconds integer DEFAULT 0 NOT NULL,
    daily_approve_cap integer,
    restrict_outcome_reporting_to_admins boolean DEFAULT false CONSTRAINT auto_approve_policies_restrict_outcome_reporting_to_ad_not_null NOT NULL,
    force_approve_min_level integer DEFAULT 3 NOT NULL,
    created_by bigint,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT auto_approve_policies_mode_check CHECK ((mode = ANY (ARRAY['inherit'::text, 'custom'::text, 'always_approve'::text, 'never_approve'::text])))
);


--
-- Name: auto_approve_policies_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.auto_approve_policies_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: auto_approve_policies_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.auto_approve_policies_id_seq OWNED BY public.auto_approve_policies.id;


--
-- Name: billing_notification_outbox; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.billing_notification_outbox (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    event_type character varying(80) NOT NULL,
    channel character varying(24) NOT NULL,
    dedupe_key character varying(255) NOT NULL,
    payload jsonb DEFAULT '{}'::jsonb NOT NULL,
    recipient_user_id bigint,
    recipient_email character varying(320),
    status character varying(32) DEFAULT 'pending'::character varying NOT NULL,
    retry_count integer DEFAULT 0 NOT NULL,
    last_error text,
    send_after timestamp with time zone DEFAULT now() NOT NULL,
    sent_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT chk_billing_notification_outbox_channel CHECK (((channel)::text = ANY (ARRAY[('in_app'::character varying)::text, ('email'::character varying)::text]))),
    CONSTRAINT chk_billing_notification_outbox_status CHECK (((status)::text = ANY (ARRAY[('pending'::character varying)::text, ('processing'::character varying)::text, ('sent'::character varying)::text, ('failed'::character varying)::text, ('cancelled'::character varying)::text])))
);


--
-- Name: billing_notification_outbox_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.billing_notification_outbox_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: billing_notification_outbox_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.billing_notification_outbox_id_seq OWNED BY public.billing_notification_outbox.id;


--
-- Name: blast_radius_hunks; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.blast_radius_hunks (
    id bigint NOT NULL,
    review_id bigint NOT NULL,
    org_id bigint NOT NULL,
    file_path text NOT NULL,
    new_start integer NOT NULL,
    new_lines integer NOT NULL,
    combined numeric(5,2) NOT NULL,
    tier character varying(32) NOT NULL,
    math_mode jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT blast_radius_hunks_tier_check CHECK (((tier)::text = ANY (ARRAY[('blast-radius-none'::character varying)::text, ('blast-radius-low'::character varying)::text, ('blast-radius-medium'::character varying)::text, ('blast-radius-high'::character varying)::text])))
);


--
-- Name: TABLE blast_radius_hunks; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON TABLE public.blast_radius_hunks IS 'Per-hunk blast radius scores, computed server-side from git-lrc''s S3 artifact at upload time. combined is the 0-100 score (see internal/blastradius.ComputeMathMode); math_mode is the full step-by-step derivation (signal-level detail included) that powers the diff viewer''s Math Mode tab without recomputing anything client-side.';


--
-- Name: COLUMN blast_radius_hunks.tier; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.blast_radius_hunks.tier IS 'One of blast-radius-{none,low,medium,high} - see internal/blastradius.Tier. Thresholds: >=66 high, >=33 medium, >0 low, else none.';


--
-- Name: blast_radius_hunks_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.blast_radius_hunks_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: blast_radius_hunks_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.blast_radius_hunks_id_seq OWNED BY public.blast_radius_hunks.id;


--
-- Name: blast_radius_reviews; Type: VIEW; Schema: public; Owner: -
--

CREATE VIEW public.blast_radius_reviews AS
 SELECT review_id,
    org_id,
    max(combined) AS combined,
    (array_agg(tier ORDER BY blast_radius_hunks.combined DESC))[1] AS tier
   FROM public.blast_radius_hunks
  GROUP BY review_id, org_id;


--
-- Name: VIEW blast_radius_reviews; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON VIEW public.blast_radius_reviews IS 'One row per review: its highest-scoring hunk''s combined score and tier. The shape Livi should query for "how many reviews had high blast radius" style questions.';


--
-- Name: chat_charts; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.chat_charts (
    id bigint NOT NULL,
    message_id bigint NOT NULL,
    title character varying(300),
    description text,
    query text,
    time_range character varying(100),
    granularity character varying(50),
    triggering_user_message text NOT NULL,
    vega_spec jsonb NOT NULL,
    raw_llm_output text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    context text[],
    stats jsonb
);


--
-- Name: chat_charts_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.chat_charts_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: chat_charts_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.chat_charts_id_seq OWNED BY public.chat_charts.id;


--
-- Name: chat_conversations; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.chat_conversations (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    user_id bigint NOT NULL,
    title character varying(200) DEFAULT 'New conversation'::character varying NOT NULL,
    session_id character varying(64),
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    deleted_at timestamp with time zone,
    search_vector tsvector,
    surface character varying(20) DEFAULT 'chat'::character varying NOT NULL,
    CONSTRAINT chat_conversations_surface_check CHECK (((surface)::text = ANY (ARRAY[('chat'::character varying)::text, ('chat_debug'::character varying)::text])))
);


--
-- Name: chat_conversations_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.chat_conversations_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: chat_conversations_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.chat_conversations_id_seq OWNED BY public.chat_conversations.id;


--
-- Name: chat_files; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.chat_files (
    id bigint NOT NULL,
    message_id bigint NOT NULL,
    kind character varying(20) DEFAULT 'csv'::character varying NOT NULL,
    filename text NOT NULL,
    title text,
    description text,
    query text,
    time_range character varying(100),
    granularity character varying(50),
    rows integer,
    data bytea NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    context text[]
);


--
-- Name: chat_files_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.chat_files_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: chat_files_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.chat_files_id_seq OWNED BY public.chat_files.id;


--
-- Name: chat_messages; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.chat_messages (
    id bigint NOT NULL,
    conversation_id bigint NOT NULL,
    role character varying(20) NOT NULL,
    content text NOT NULL,
    raw_history_entry jsonb NOT NULL,
    turn_seq integer NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    search_vector tsvector,
    debug_artifacts jsonb,
    CONSTRAINT chat_messages_role_check CHECK (((role)::text = ANY (ARRAY[('user'::character varying)::text, ('assistant'::character varying)::text])))
);


--
-- Name: chat_messages_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.chat_messages_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: chat_messages_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.chat_messages_id_seq OWNED BY public.chat_messages.id;


--
-- Name: ci_rulesets; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.ci_rulesets (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    jq_expr text NOT NULL,
    created_by bigint,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);


--
-- Name: TABLE ci_rulesets; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON TABLE public.ci_rulesets IS 'Org-scoped CI/CD gate rules: jq_expr is run against a canonical per-review findings document; a truthy result blocks the CI job (see evaluateCIRuleset).';


--
-- Name: COLUMN ci_rulesets.jq_expr; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.ci_rulesets.jq_expr IS 'A jq expression evaluated against {review_id, org_id, repository, provider, status, findings[], counts{by_severity,by_category,total}}. Truthy result => block.';


--
-- Name: ci_rulesets_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.ci_rulesets_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: ci_rulesets_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.ci_rulesets_id_seq OWNED BY public.ci_rulesets.id;


--
-- Name: dashboard_cache; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.dashboard_cache (
    id integer DEFAULT 1 NOT NULL,
    data jsonb DEFAULT '{}'::jsonb NOT NULL,
    updated_at timestamp with time zone DEFAULT now(),
    created_at timestamp with time zone DEFAULT now(),
    org_id bigint DEFAULT 1 NOT NULL,
    json_raw jsonb DEFAULT '{}'::jsonb NOT NULL,
    final_json jsonb DEFAULT '{}'::jsonb NOT NULL
);


--
-- Name: TABLE dashboard_cache; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON TABLE public.dashboard_cache IS 'Precomputed per-org dashboard widget data. json_raw = one entry per calendar day (source of truth, unbounded retention). final_json = derived day/week/month/all summaries read by GET /api/v1/dashboard. Refreshed by DashboardCacheManager every 5 min. Legacy id/data/created_at columns predate this repurposing (20250805104629) and are unused by current code.';


--
-- Name: datadog_service_links; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.datadog_service_links (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    repository_id bigint NOT NULL,
    service_name text NOT NULL,
    environment text DEFAULT 'prod'::text NOT NULL,
    match_method text DEFAULT 'manual'::text NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    backfill_status text DEFAULT 'pending'::text NOT NULL,
    backfill_error text,
    backfill_started_at timestamp with time zone,
    backfill_finished_at timestamp with time zone,
    events_imported integer DEFAULT 0 NOT NULL,
    prs_matched integer DEFAULT 0 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    backfill_progress smallint DEFAULT 0 NOT NULL,
    backfill_stage text,
    CONSTRAINT datadog_service_links_backfill_progress_check CHECK (((backfill_progress >= 0) AND (backfill_progress <= 100))),
    CONSTRAINT datadog_service_links_backfill_status_check CHECK ((backfill_status = ANY (ARRAY['pending'::text, 'running'::text, 'done'::text, 'error'::text]))),
    CONSTRAINT datadog_service_links_match_method_check CHECK ((match_method = ANY (ARRAY['tag_match'::text, 'deploy_match'::text, 'manual'::text, 'fuzzy_match'::text])))
);


--
-- Name: TABLE datadog_service_links; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON TABLE public.datadog_service_links IS 'Maps a LiveReview repository to zero or more Datadog services (by service name + environment), each with its own backfill status and mapping tier.';


--
-- Name: datadog_service_links_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.datadog_service_links_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: datadog_service_links_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.datadog_service_links_id_seq OWNED BY public.datadog_service_links.id;


--
-- Name: datadog_signals; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.datadog_signals (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    repository_id bigint NOT NULL,
    service_name text NOT NULL,
    signal_type text NOT NULL,
    file_path text,
    function_name text,
    peer_service text,
    correlation_level text DEFAULT 'service'::text NOT NULL,
    window_start timestamp with time zone NOT NULL,
    window_end timestamp with time zone NOT NULL,
    value double precision DEFAULT 0 NOT NULL,
    event_count integer DEFAULT 0 NOT NULL,
    detail_url text,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT datadog_signals_correlation_level_check CHECK ((correlation_level = ANY (ARRAY['file'::text, 'service'::text, 'dependency'::text]))),
    CONSTRAINT datadog_signals_type_check CHECK ((signal_type = ANY (ARRAY['datadog_error_count'::text, 'datadog_error_rate'::text, 'datadog_p95_latency_ms'::text, 'datadog_db_query_time_ms'::text, 'datadog_apdex_deficit'::text, 'datadog_infra_saturation'::text, 'datadog_pod_restarts'::text, 'datadog_slo_burn'::text, 'datadog_alert_violations'::text, 'datadog_deploy_regression'::text, 'datadog_dependency_errors'::text, 'datadog_incident_count'::text])))
);


--
-- Name: TABLE datadog_signals; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON TABLE public.datadog_signals IS 'Rolling-window production signals pulled from Datadog, tagged with an explicit correlation_level (file/service/dependency) so indirect evidence is never presented as an exact file finding.';


--
-- Name: datadog_signals_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.datadog_signals_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: datadog_signals_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.datadog_signals_id_seq OWNED BY public.datadog_signals.id;


--
-- Name: instance_details; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.instance_details (
    id integer NOT NULL,
    livereview_prod_url text,
    created_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    updated_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    admin_password text NOT NULL
);


--
-- Name: instance_details_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.instance_details_id_seq
    AS integer
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: instance_details_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.instance_details_id_seq OWNED BY public.instance_details.id;


--
-- Name: integration_tokens; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.integration_tokens (
    id bigint NOT NULL,
    provider text NOT NULL,
    provider_app_id text NOT NULL,
    access_token text NOT NULL,
    refresh_token text,
    token_type text,
    scope text,
    expires_at timestamp with time zone,
    metadata jsonb DEFAULT '{}'::jsonb,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    code text,
    connection_name text NOT NULL,
    provider_url text NOT NULL,
    client_secret text,
    pat_token text,
    projects_cache jsonb,
    org_id bigint DEFAULT 1 NOT NULL
);


--
-- Name: integration_tokens_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.integration_tokens_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: integration_tokens_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.integration_tokens_id_seq OWNED BY public.integration_tokens.id;


--
-- Name: learning_events; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.learning_events (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    learning_id uuid NOT NULL,
    org_id bigint NOT NULL,
    action text NOT NULL,
    provider text NOT NULL,
    thread_id text,
    comment_id text,
    repository text,
    commit_sha text,
    file_path text,
    line_start integer,
    line_end integer,
    actor_id bigint,
    reason_snippet text,
    classifier text,
    context jsonb,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT learning_events_action_check CHECK ((action = ANY (ARRAY['add'::text, 'update'::text, 'delete'::text, 'restore'::text])))
);


--
-- Name: learnings; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.learnings (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    short_id text NOT NULL,
    org_id bigint NOT NULL,
    scope_kind public.learning_scope NOT NULL,
    repo_id text,
    title text NOT NULL,
    body text NOT NULL,
    tags text[] DEFAULT '{}'::text[] NOT NULL,
    status public.learning_status DEFAULT 'active'::public.learning_status NOT NULL,
    confidence integer DEFAULT 1 NOT NULL,
    simhash bigint NOT NULL,
    embedding bytea,
    tsv tsvector GENERATED ALWAYS AS (to_tsvector('simple'::regconfig, ((COALESCE(title, ''::text) || ' '::text) || COALESCE(body, ''::text)))) STORED,
    source_urls text[] DEFAULT '{}'::text[] NOT NULL,
    source_context jsonb,
    created_by bigint,
    updated_by bigint,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);


--
-- Name: license_log; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.license_log (
    id bigint NOT NULL,
    subscription_id bigint,
    user_id bigint,
    org_id bigint,
    event_type character varying(100) NOT NULL,
    actor_id bigint,
    razorpay_event_id character varying(255),
    metadata jsonb,
    processed boolean DEFAULT true,
    processed_at timestamp with time zone,
    error_message text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    description text
);


--
-- Name: license_log_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.license_log_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: license_log_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.license_log_id_seq OWNED BY public.license_log.id;


--
-- Name: license_seat_assignments; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.license_seat_assignments (
    id bigint NOT NULL,
    user_id bigint NOT NULL,
    assigned_by_user_id bigint,
    assigned_at timestamp with time zone DEFAULT now() NOT NULL,
    revoked_at timestamp with time zone,
    is_active boolean DEFAULT true NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);


--
-- Name: license_seat_assignments_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.license_seat_assignments_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: license_seat_assignments_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.license_seat_assignments_id_seq OWNED BY public.license_seat_assignments.id;


--
-- Name: license_state; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.license_state (
    id smallint DEFAULT 1 NOT NULL,
    token text,
    kid character varying(32),
    subject character varying(255),
    app_name character varying(128),
    seat_count integer,
    unlimited boolean DEFAULT false,
    issued_at timestamp with time zone,
    expires_at timestamp with time zone,
    last_validated_at timestamp with time zone,
    last_validation_error_code character varying(64),
    validation_failures integer DEFAULT 0,
    status character varying(32) DEFAULT 'missing'::character varying NOT NULL,
    grace_started_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now(),
    updated_at timestamp with time zone DEFAULT now()
);


--
-- Name: loc_lifecycle_log; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.loc_lifecycle_log (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    event_type character varying(80) NOT NULL,
    threshold_percent integer,
    usage_ledger_id bigint,
    plan_code character varying(64),
    event_key character varying(255) NOT NULL,
    payload jsonb DEFAULT '{}'::jsonb NOT NULL,
    notified_email boolean DEFAULT false NOT NULL,
    notified_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT chk_loc_lifecycle_threshold_range CHECK (((threshold_percent IS NULL) OR ((threshold_percent >= 0) AND (threshold_percent <= 100))))
);


--
-- Name: loc_lifecycle_log_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.loc_lifecycle_log_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: loc_lifecycle_log_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.loc_lifecycle_log_id_seq OWNED BY public.loc_lifecycle_log.id;


--
-- Name: loc_usage_ledger; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.loc_usage_ledger (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    review_id bigint,
    user_id bigint,
    operation_type character varying(64) NOT NULL,
    trigger_source character varying(64) NOT NULL,
    operation_id character varying(128) NOT NULL,
    idempotency_key character varying(255) NOT NULL,
    billable_loc bigint NOT NULL,
    accounted_at timestamp with time zone DEFAULT now() NOT NULL,
    billing_period_start timestamp with time zone NOT NULL,
    billing_period_end timestamp with time zone NOT NULL,
    status character varying(32) DEFAULT 'accounted'::character varying NOT NULL,
    metadata jsonb DEFAULT '{}'::jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    provider character varying(64),
    model character varying(128),
    pricing_version character varying(64),
    input_tokens bigint,
    output_tokens bigint,
    llm_cost_usd double precision,
    actor_kind character varying(16),
    actor_email_snapshot character varying(320),
    CONSTRAINT chk_loc_usage_ledger_actor_kind CHECK (((actor_kind IS NULL) OR ((actor_kind)::text = ANY (ARRAY[('member'::character varying)::text, ('system'::character varying)::text, ('unknown'::character varying)::text])))),
    CONSTRAINT chk_loc_usage_ledger_billable_positive CHECK ((billable_loc > 0)),
    CONSTRAINT chk_loc_usage_ledger_cost_non_negative CHECK (((llm_cost_usd IS NULL) OR (llm_cost_usd >= (0)::double precision))),
    CONSTRAINT chk_loc_usage_ledger_input_tokens_non_negative CHECK (((input_tokens IS NULL) OR (input_tokens >= 0))),
    CONSTRAINT chk_loc_usage_ledger_output_tokens_non_negative CHECK (((output_tokens IS NULL) OR (output_tokens >= 0))),
    CONSTRAINT chk_loc_usage_ledger_period_valid CHECK ((billing_period_end > billing_period_start)),
    CONSTRAINT chk_loc_usage_ledger_status_valid CHECK (((status)::text = ANY (ARRAY[('accounted'::character varying)::text, ('ignored'::character varying)::text])))
);


--
-- Name: loc_usage_ledger_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.loc_usage_ledger_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: loc_usage_ledger_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.loc_usage_ledger_id_seq OWNED BY public.loc_usage_ledger.id;


--
-- Name: newrelic_entity_links; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.newrelic_entity_links (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    repository_id bigint NOT NULL,
    entity_guid text NOT NULL,
    entity_name text NOT NULL,
    entity_type text NOT NULL,
    match_method text DEFAULT 'manual'::text NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    backfill_status text DEFAULT 'pending'::text NOT NULL,
    backfill_error text,
    backfill_started_at timestamp with time zone,
    backfill_finished_at timestamp with time zone,
    events_imported integer DEFAULT 0 NOT NULL,
    prs_matched integer DEFAULT 0 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT newrelic_entity_links_backfill_status_check CHECK ((backfill_status = ANY (ARRAY['pending'::text, 'running'::text, 'done'::text, 'error'::text]))),
    CONSTRAINT newrelic_entity_links_match_method_check CHECK ((match_method = ANY (ARRAY['tag_match'::text, 'deploy_match'::text, 'manual'::text]))),
    CONSTRAINT newrelic_entity_links_type_check CHECK ((entity_type = ANY (ARRAY['APM'::text, 'BROWSER'::text, 'MOBILE'::text, 'INFRA_HOST'::text, 'KUBERNETES'::text, 'SYNTHETIC'::text])))
);


--
-- Name: TABLE newrelic_entity_links; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON TABLE public.newrelic_entity_links IS 'Maps a LiveReview repository to zero or more New Relic entities (APM/Browser/Mobile/Infra/Kubernetes/Synthetic), each with its own backfill status and the mapping tier that created it.';


--
-- Name: newrelic_entity_links_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.newrelic_entity_links_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: newrelic_entity_links_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.newrelic_entity_links_id_seq OWNED BY public.newrelic_entity_links.id;


--
-- Name: newrelic_signals; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.newrelic_signals (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    repository_id bigint NOT NULL,
    entity_guid text NOT NULL,
    entity_type text NOT NULL,
    signal_type text NOT NULL,
    file_path text,
    function_name text,
    window_start timestamp with time zone NOT NULL,
    window_end timestamp with time zone NOT NULL,
    value double precision DEFAULT 0 NOT NULL,
    event_count integer DEFAULT 0 NOT NULL,
    detail_url text,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT newrelic_signals_type_check CHECK ((signal_type = ANY (ARRAY['error_group_count'::text, 'apdex_deficit'::text, 'p95_latency_ms'::text, 'db_query_time_ms'::text, 'host_cpu_saturation'::text, 'host_memory_saturation'::text, 'pod_restart_count'::text, 'pod_oom_killed_count'::text, 'synthetic_failure_rate'::text, 'synthetic_latency_ms'::text, 'browser_js_error_rate'::text, 'core_web_vital_regression'::text, 'mobile_crash_rate'::text, 'log_error_count'::text, 'span_error_rate'::text, 'alert_violation_count'::text, 'deploy_regression_flag'::text, 'performance_risk_score'::text])))
);


--
-- Name: TABLE newrelic_signals; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON TABLE public.newrelic_signals IS 'Rolling-window production signals pulled from New Relic, generic across entity/signal types since Apdex/CPU%/pod-restarts/crash-rate are not comparable units -- consumed as extra risk-model features and surfaced on the review as a best-effort artifact.';


--
-- Name: newrelic_signals_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.newrelic_signals_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: newrelic_signals_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.newrelic_signals_id_seq OWNED BY public.newrelic_signals.id;


--
-- Name: org_billing_state; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.org_billing_state (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    current_plan_code character varying(64) NOT NULL,
    billing_period_start timestamp with time zone NOT NULL,
    billing_period_end timestamp with time zone NOT NULL,
    loc_used_month bigint DEFAULT 0 NOT NULL,
    loc_blocked boolean DEFAULT false NOT NULL,
    trial_started_at timestamp with time zone,
    trial_ends_at timestamp with time zone,
    trial_readonly boolean DEFAULT false NOT NULL,
    scheduled_plan_code character varying(64),
    scheduled_plan_effective_at timestamp with time zone,
    last_reset_at timestamp with time zone DEFAULT now() NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    upgrade_loc_grant_current_cycle bigint DEFAULT 0 NOT NULL,
    upgrade_loc_grant_expires_at timestamp with time zone,
    free_managed_ai_granted_at timestamp with time zone,
    appsumo_managed_loc_allowance bigint,
    appsumo_managed_started_at timestamp with time zone,
    CONSTRAINT chk_org_billing_loc_used_non_negative CHECK ((loc_used_month >= 0)),
    CONSTRAINT chk_org_billing_period_valid CHECK ((billing_period_end > billing_period_start)),
    CONSTRAINT chk_org_billing_schedule_pair CHECK ((((scheduled_plan_code IS NULL) AND (scheduled_plan_effective_at IS NULL)) OR ((scheduled_plan_code IS NOT NULL) AND (scheduled_plan_effective_at IS NOT NULL)))),
    CONSTRAINT chk_org_billing_trial_window_valid CHECK (((trial_ends_at IS NULL) OR (trial_started_at IS NULL) OR (trial_ends_at > trial_started_at))),
    CONSTRAINT chk_org_billing_upgrade_loc_grant_non_negative CHECK ((upgrade_loc_grant_current_cycle >= 0))
);


--
-- Name: org_billing_state_audit; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.org_billing_state_audit (
    id bigint NOT NULL,
    org_id bigint,
    old_plan_code text,
    new_plan_code text,
    changed_at timestamp with time zone DEFAULT now(),
    client_addr inet,
    application_name text,
    db_user text,
    backend_pid integer
);


--
-- Name: org_billing_state_audit_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.org_billing_state_audit_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: org_billing_state_audit_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.org_billing_state_audit_id_seq OWNED BY public.org_billing_state_audit.id;


--
-- Name: org_billing_state_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.org_billing_state_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: org_billing_state_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.org_billing_state_id_seq OWNED BY public.org_billing_state.id;


--
-- Name: org_datadog_configs; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.org_datadog_configs (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    api_key text NOT NULL,
    app_key text NOT NULL,
    site text DEFAULT 'datadoghq.com'::text NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    sync_interval_minutes integer DEFAULT 60 NOT NULL,
    lookback_days integer DEFAULT 30 NOT NULL,
    last_synced_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT org_datadog_configs_site_check CHECK ((site = ANY (ARRAY['datadoghq.com'::text, 'datadoghq.eu'::text, 'us3.datadoghq.com'::text, 'us5.datadoghq.com'::text, 'ap1.datadoghq.com'::text])))
);


--
-- Name: TABLE org_datadog_configs; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON TABLE public.org_datadog_configs IS 'Per-org Datadog API/Application keys, site and sync cadence for the production-signals integration. One row per org.';


--
-- Name: org_datadog_configs_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.org_datadog_configs_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: org_datadog_configs_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.org_datadog_configs_id_seq OWNED BY public.org_datadog_configs.id;


--
-- Name: org_discord_configs; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.org_discord_configs (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    bot_token text NOT NULL,
    api_key text DEFAULT ''::text NOT NULL,
    guild_id text DEFAULT ''::text NOT NULL,
    enabled boolean DEFAULT false NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    application_id text DEFAULT ''::text NOT NULL
);


--
-- Name: TABLE org_discord_configs; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON TABLE public.org_discord_configs IS 'Per-org Discord bot configuration';


--
-- Name: COLUMN org_discord_configs.bot_token; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.org_discord_configs.bot_token IS 'Discord bot token';


--
-- Name: COLUMN org_discord_configs.guild_id; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.org_discord_configs.guild_id IS 'Discord guild (server) ID, learned after first auth test';


--
-- Name: COLUMN org_discord_configs.application_id; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.org_discord_configs.application_id IS 'Discord Application ID, used to build the OAuth2 bot invite URL';


--
-- Name: org_discord_configs_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.org_discord_configs_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: org_discord_configs_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.org_discord_configs_id_seq OWNED BY public.org_discord_configs.id;


--
-- Name: org_newrelic_configs; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.org_newrelic_configs (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    api_key text NOT NULL,
    account_id text NOT NULL,
    region text DEFAULT 'US'::text NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    sync_interval_minutes integer DEFAULT 60 NOT NULL,
    lookback_days integer DEFAULT 30 NOT NULL,
    last_synced_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT org_newrelic_configs_region_check CHECK ((region = ANY (ARRAY['US'::text, 'EU'::text])))
);


--
-- Name: TABLE org_newrelic_configs; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON TABLE public.org_newrelic_configs IS 'Per-org New Relic API credentials (User API Key + account ID + region) and sync cadence for the production-signals integration. One row per org (org_id UNIQUE).';


--
-- Name: org_newrelic_configs_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.org_newrelic_configs_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: org_newrelic_configs_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.org_newrelic_configs_id_seq OWNED BY public.org_newrelic_configs.id;


--
-- Name: org_review_ai_settings; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.org_review_ai_settings (
    org_id bigint NOT NULL,
    helper_enabled boolean DEFAULT true NOT NULL,
    helper_mode character varying(32) DEFAULT 'concise_then_expand'::character varying NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    preferred_max_concurrent_batches integer,
    preferred_review_timeout_seconds integer,
    CONSTRAINT org_review_ai_settings_helper_mode_check CHECK (((helper_mode)::text = ANY (ARRAY[('concise_then_expand'::character varying)::text, ('polish_only'::character varying)::text]))),
    CONSTRAINT org_review_ai_settings_preferred_max_concurrent_batches_check CHECK (((preferred_max_concurrent_batches IS NULL) OR (preferred_max_concurrent_batches > 0))),
    CONSTRAINT org_review_ai_settings_preferred_review_timeout_seconds_check CHECK (((preferred_review_timeout_seconds IS NULL) OR (preferred_review_timeout_seconds > 0)))
);


--
-- Name: org_security_standards; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.org_security_standards (
    org_id bigint NOT NULL,
    standard_id bigint NOT NULL,
    enabled boolean NOT NULL,
    updated_by bigint,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);


--
-- Name: org_sentry_configs; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.org_sentry_configs (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    api_token text NOT NULL,
    sentry_org_slug text NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    sync_interval_minutes integer DEFAULT 60 NOT NULL,
    lookback_days integer DEFAULT 30 NOT NULL,
    last_synced_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);


--
-- Name: TABLE org_sentry_configs; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON TABLE public.org_sentry_configs IS 'Per-org Sentry API credentials + sync cadence for the production-signals integration (docs/sentry-signals plan). One row per org (org_id UNIQUE).';


--
-- Name: org_sentry_configs_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.org_sentry_configs_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: org_sentry_configs_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.org_sentry_configs_id_seq OWNED BY public.org_sentry_configs.id;


--
-- Name: org_share_settings; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.org_share_settings (
    org_id bigint NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    default_expiry_days integer,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT org_share_settings_default_expiry_days_check CHECK ((default_expiry_days > 0))
);


--
-- Name: org_slack_configs; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.org_slack_configs (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    bot_token text NOT NULL,
    api_key text NOT NULL,
    team_id text DEFAULT ''::text NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    app_token text DEFAULT ''::text NOT NULL
);


--
-- Name: TABLE org_slack_configs; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON TABLE public.org_slack_configs IS 'Per-org Slack bot configuration';


--
-- Name: COLUMN org_slack_configs.team_id; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.org_slack_configs.team_id IS 'Slack workspace team ID, learned after first auth test';


--
-- Name: COLUMN org_slack_configs.app_token; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.org_slack_configs.app_token IS 'Slack Socket Mode app-level token (xapp-...) owned by the installing org, used to open the real-time events socket';


--
-- Name: org_slack_configs_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.org_slack_configs_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: org_slack_configs_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.org_slack_configs_id_seq OWNED BY public.org_slack_configs.id;


--
-- Name: org_sso_configs; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.org_sso_configs (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    provider_type character varying(16) NOT NULL,
    display_name character varying(255) NOT NULL,
    enabled boolean DEFAULT false NOT NULL,
    oidc_issuer character varying(512),
    oidc_client_id character varying(512),
    oidc_client_secret_enc text,
    oidc_scopes text,
    saml_idp_metadata_url character varying(512),
    saml_idp_metadata_xml text,
    saml_idp_entity_id character varying(512),
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by_user_id bigint,
    reconciliation_enabled boolean DEFAULT false NOT NULL,
    reconciliation_interval text DEFAULT 'daily'::text NOT NULL,
    last_reconciled_at timestamp with time zone,
    CONSTRAINT org_sso_configs_provider_type_check CHECK (((provider_type)::text = ANY (ARRAY[('oidc'::character varying)::text, ('saml'::character varying)::text]))),
    CONSTRAINT org_sso_configs_reconciliation_interval_check CHECK ((reconciliation_interval = ANY (ARRAY['hourly'::text, 'daily'::text, 'weekly'::text])))
);


--
-- Name: org_sso_configs_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.org_sso_configs_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: org_sso_configs_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.org_sso_configs_id_seq OWNED BY public.org_sso_configs.id;


--
-- Name: org_teams_configs; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.org_teams_configs (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    bot_app_id text NOT NULL,
    bot_password text NOT NULL,
    api_key text DEFAULT ''::text NOT NULL,
    tenant_id text DEFAULT ''::text NOT NULL,
    enabled boolean DEFAULT false NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);


--
-- Name: TABLE org_teams_configs; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON TABLE public.org_teams_configs IS 'Per-org Microsoft Teams bot configuration';


--
-- Name: COLUMN org_teams_configs.bot_app_id; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.org_teams_configs.bot_app_id IS 'Microsoft App ID for the Teams bot';


--
-- Name: COLUMN org_teams_configs.bot_password; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.org_teams_configs.bot_password IS 'Microsoft App Password (client secret) for the Teams bot';


--
-- Name: org_teams_configs_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.org_teams_configs_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: org_teams_configs_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.org_teams_configs_id_seq OWNED BY public.org_teams_configs.id;


--
-- Name: orgs; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.orgs (
    id bigint NOT NULL,
    name character varying(255) NOT NULL,
    description text,
    created_at timestamp with time zone DEFAULT now(),
    updated_at timestamp with time zone DEFAULT now(),
    settings jsonb DEFAULT '{}'::jsonb,
    is_active boolean DEFAULT true NOT NULL,
    created_by_user_id bigint,
    subscription_plan character varying(50) DEFAULT 'free'::character varying,
    max_users integer DEFAULT 10,
    signup_path text,
    first_github_connect_notified_at timestamp with time zone,
    first_review_notified_at timestamp with time zone
);


--
-- Name: orgs_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.orgs_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: orgs_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.orgs_id_seq OWNED BY public.orgs.id;


--
-- Name: plan_catalog; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.plan_catalog (
    id bigint NOT NULL,
    plan_code character varying(64) NOT NULL,
    display_name character varying(120) NOT NULL,
    active boolean DEFAULT true NOT NULL,
    rank integer NOT NULL,
    monthly_price_usd integer NOT NULL,
    monthly_loc_limit bigint NOT NULL,
    feature_flags jsonb DEFAULT '[]'::jsonb NOT NULL,
    trial_enabled boolean DEFAULT false NOT NULL,
    trial_days integer DEFAULT 0 NOT NULL,
    envelope_show_price boolean DEFAULT true NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    metering_price_usd integer,
    CONSTRAINT chk_plan_catalog_loc_non_negative CHECK (((monthly_loc_limit >= 0) OR (monthly_loc_limit = '-1'::integer))),
    CONSTRAINT chk_plan_catalog_metering_price_non_negative CHECK (((metering_price_usd IS NULL) OR (metering_price_usd >= 0))),
    CONSTRAINT chk_plan_catalog_price_non_negative CHECK ((monthly_price_usd >= 0)),
    CONSTRAINT chk_plan_catalog_rank_non_negative CHECK ((rank >= 0)),
    CONSTRAINT chk_plan_catalog_trial_config CHECK ((((trial_enabled = true) AND (trial_days > 0)) OR (trial_enabled = false))),
    CONSTRAINT chk_plan_catalog_trial_days_non_negative CHECK ((trial_days >= 0))
);


--
-- Name: plan_catalog_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.plan_catalog_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: plan_catalog_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.plan_catalog_id_seq OWNED BY public.plan_catalog.id;


--
-- Name: prompt_application_context; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.prompt_application_context (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    ai_connector_id integer,
    integration_token_id bigint,
    group_identifier text,
    repository text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);


--
-- Name: prompt_application_context_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.prompt_application_context_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: prompt_application_context_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.prompt_application_context_id_seq OWNED BY public.prompt_application_context.id;


--
-- Name: prompt_chunks; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.prompt_chunks (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    application_context_id bigint NOT NULL,
    prompt_key text NOT NULL,
    variable_name text NOT NULL,
    chunk_type text NOT NULL,
    title text,
    body text NOT NULL,
    sequence_index integer DEFAULT 1000 NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    allow_markdown boolean DEFAULT true NOT NULL,
    redact_on_log boolean DEFAULT false NOT NULL,
    created_by bigint,
    updated_by bigint,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);


--
-- Name: prompt_chunks_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.prompt_chunks_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: prompt_chunks_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.prompt_chunks_id_seq OWNED BY public.prompt_chunks.id;


--
-- Name: pull_requests; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.pull_requests (
    id bigint NOT NULL,
    repository_id bigint NOT NULL,
    org_id bigint NOT NULL,
    provider text NOT NULL,
    provider_pr_id text NOT NULL,
    number integer NOT NULL,
    title text DEFAULT ''::text NOT NULL,
    description text,
    state text NOT NULL,
    author_id text,
    author_username text,
    author_name text,
    author_avatar_url text,
    source_branch text,
    target_branch text,
    web_url text NOT NULL,
    provider_created_at timestamp with time zone,
    provider_updated_at timestamp with time zone,
    last_synced_at timestamp with time zone DEFAULT now() NOT NULL,
    last_synced_source text DEFAULT 'poll'::text NOT NULL,
    metadata jsonb DEFAULT '{}'::jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    links_comment_posted_at timestamp with time zone,
    author_email text,
    CONSTRAINT pull_requests_last_synced_source_check CHECK ((last_synced_source = ANY (ARRAY['webhook'::text, 'poll'::text, 'backfill'::text]))),
    CONSTRAINT pull_requests_state_check CHECK ((state = ANY (ARRAY['open'::text, 'closed'::text, 'merged'::text])))
);


--
-- Name: TABLE pull_requests; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON TABLE public.pull_requests IS 'Canonical pull/merge request per repository, normalized across providers and kept in sync via webhook + periodic reconciliation.';


--
-- Name: COLUMN pull_requests.state; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.pull_requests.state IS 'Normalized state: open | closed | merged. Mapping is provider-specific (see internal/prsync).';


--
-- Name: COLUMN pull_requests.last_synced_source; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.pull_requests.last_synced_source IS 'How last_synced_at was set: webhook | poll | backfill.';


--
-- Name: pull_requests_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.pull_requests_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: pull_requests_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.pull_requests_id_seq OWNED BY public.pull_requests.id;


--
-- Name: push_subscriptions; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.push_subscriptions (
    id bigint NOT NULL,
    user_id bigint NOT NULL,
    endpoint text NOT NULL,
    p256dh text NOT NULL,
    auth_key text NOT NULL,
    user_agent text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    last_used_at timestamp with time zone
);


--
-- Name: push_subscriptions_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.push_subscriptions_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: push_subscriptions_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.push_subscriptions_id_seq OWNED BY public.push_subscriptions.id;


--
-- Name: quota_batch_settlements; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.quota_batch_settlements (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    review_id bigint,
    operation_type character varying(64) NOT NULL,
    trigger_source character varying(64) NOT NULL,
    operation_id character varying(128) NOT NULL,
    idempotency_key character varying(255) NOT NULL,
    batch_index integer NOT NULL,
    plan_code character varying(64) NOT NULL,
    policy_provider_key character varying(64) NOT NULL,
    pricing_version character varying(64) NOT NULL,
    raw_loc_batch bigint NOT NULL,
    effective_loc_batch bigint NOT NULL,
    extra_effective_loc_batch bigint NOT NULL,
    diff_input_tokens_batch bigint NOT NULL,
    context_chars_batch bigint NOT NULL,
    context_tokens_batch bigint NOT NULL,
    allowed_context_tokens_batch bigint NOT NULL,
    extra_context_tokens_batch bigint NOT NULL,
    provider_total_input_tokens_batch bigint CONSTRAINT quota_batch_settlements_provider_total_input_tokens_ba_not_null NOT NULL,
    output_tokens_batch bigint NOT NULL,
    input_cost_usd_batch double precision NOT NULL,
    output_cost_usd_batch double precision NOT NULL,
    total_cost_usd_batch double precision NOT NULL,
    context_tokens_per_loc_allowance double precision CONSTRAINT quota_batch_settlements_context_tokens_per_loc_allowan_not_null NOT NULL,
    accounted_at timestamp with time zone DEFAULT now() NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT chk_quota_batch_allowed_context_tokens_non_negative CHECK ((allowed_context_tokens_batch >= 0)),
    CONSTRAINT chk_quota_batch_context_allowance_non_negative CHECK ((context_tokens_per_loc_allowance >= (0)::double precision)),
    CONSTRAINT chk_quota_batch_context_chars_non_negative CHECK ((context_chars_batch >= 0)),
    CONSTRAINT chk_quota_batch_context_tokens_non_negative CHECK ((context_tokens_batch >= 0)),
    CONSTRAINT chk_quota_batch_diff_tokens_non_negative CHECK ((diff_input_tokens_batch >= 0)),
    CONSTRAINT chk_quota_batch_effective_loc_non_negative CHECK ((effective_loc_batch >= 0)),
    CONSTRAINT chk_quota_batch_extra_context_tokens_non_negative CHECK ((extra_context_tokens_batch >= 0)),
    CONSTRAINT chk_quota_batch_extra_loc_non_negative CHECK ((extra_effective_loc_batch >= 0)),
    CONSTRAINT chk_quota_batch_index_positive CHECK ((batch_index > 0)),
    CONSTRAINT chk_quota_batch_input_cost_non_negative CHECK ((input_cost_usd_batch >= (0)::double precision)),
    CONSTRAINT chk_quota_batch_output_cost_non_negative CHECK ((output_cost_usd_batch >= (0)::double precision)),
    CONSTRAINT chk_quota_batch_output_tokens_non_negative CHECK ((output_tokens_batch >= 0)),
    CONSTRAINT chk_quota_batch_provider_input_tokens_non_negative CHECK ((provider_total_input_tokens_batch >= 0)),
    CONSTRAINT chk_quota_batch_raw_loc_non_negative CHECK ((raw_loc_batch >= 0)),
    CONSTRAINT chk_quota_batch_total_cost_non_negative CHECK ((total_cost_usd_batch >= (0)::double precision))
);


--
-- Name: quota_batch_settlements_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.quota_batch_settlements_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: quota_batch_settlements_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.quota_batch_settlements_id_seq OWNED BY public.quota_batch_settlements.id;


--
-- Name: quota_operation_aggregates; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.quota_operation_aggregates (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    review_id bigint,
    operation_type character varying(64) NOT NULL,
    trigger_source character varying(64) NOT NULL,
    operation_id character varying(128) NOT NULL,
    idempotency_key character varying(255) NOT NULL,
    plan_code character varying(64) NOT NULL,
    provider character varying(64),
    model character varying(128),
    pricing_version character varying(64) NOT NULL,
    batch_count integer NOT NULL,
    raw_loc_total bigint NOT NULL,
    effective_loc_total bigint NOT NULL,
    extra_effective_loc_total bigint NOT NULL,
    diff_input_tokens_total bigint NOT NULL,
    context_chars_total bigint NOT NULL,
    context_tokens_total bigint NOT NULL,
    allowed_context_tokens_total bigint CONSTRAINT quota_operation_aggregates_allowed_context_tokens_tota_not_null NOT NULL,
    extra_context_tokens_total bigint NOT NULL,
    provider_total_input_tokens_total bigint CONSTRAINT quota_operation_aggregates_provider_total_input_tokens_not_null NOT NULL,
    output_tokens_total bigint NOT NULL,
    input_cost_usd_total double precision NOT NULL,
    output_cost_usd_total double precision NOT NULL,
    total_cost_usd_total double precision NOT NULL,
    finalized_at timestamp with time zone DEFAULT now() NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT chk_quota_operation_allowed_context_tokens_non_negative CHECK ((allowed_context_tokens_total >= 0)),
    CONSTRAINT chk_quota_operation_batch_count_positive CHECK ((batch_count > 0)),
    CONSTRAINT chk_quota_operation_context_chars_non_negative CHECK ((context_chars_total >= 0)),
    CONSTRAINT chk_quota_operation_context_tokens_non_negative CHECK ((context_tokens_total >= 0)),
    CONSTRAINT chk_quota_operation_diff_tokens_non_negative CHECK ((diff_input_tokens_total >= 0)),
    CONSTRAINT chk_quota_operation_effective_loc_non_negative CHECK ((effective_loc_total >= 0)),
    CONSTRAINT chk_quota_operation_extra_context_tokens_non_negative CHECK ((extra_context_tokens_total >= 0)),
    CONSTRAINT chk_quota_operation_extra_loc_non_negative CHECK ((extra_effective_loc_total >= 0)),
    CONSTRAINT chk_quota_operation_input_cost_non_negative CHECK ((input_cost_usd_total >= (0)::double precision)),
    CONSTRAINT chk_quota_operation_output_cost_non_negative CHECK ((output_cost_usd_total >= (0)::double precision)),
    CONSTRAINT chk_quota_operation_output_tokens_non_negative CHECK ((output_tokens_total >= 0)),
    CONSTRAINT chk_quota_operation_provider_input_tokens_non_negative CHECK ((provider_total_input_tokens_total >= 0)),
    CONSTRAINT chk_quota_operation_raw_loc_non_negative CHECK ((raw_loc_total >= 0)),
    CONSTRAINT chk_quota_operation_total_cost_non_negative CHECK ((total_cost_usd_total >= (0)::double precision))
);


--
-- Name: quota_operation_aggregates_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.quota_operation_aggregates_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: quota_operation_aggregates_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.quota_operation_aggregates_id_seq OWNED BY public.quota_operation_aggregates.id;


--
-- Name: quota_policy_catalog; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.quota_policy_catalog (
    id bigint NOT NULL,
    plan_code character varying(64) NOT NULL,
    provider_key character varying(64) NOT NULL,
    input_chars_per_loc integer NOT NULL,
    output_chars_per_loc integer NOT NULL,
    chars_per_token integer NOT NULL,
    loc_budget_ratio double precision NOT NULL,
    context_budget_ratio double precision NOT NULL,
    ops_reserved_ratio double precision NOT NULL,
    input_cost_per_million_tokens_usd double precision NOT NULL,
    output_cost_per_million_tokens_usd double precision CONSTRAINT quota_policy_catalog_output_cost_per_million_tokens_us_not_null NOT NULL,
    rounding_scale integer DEFAULT 6 NOT NULL,
    active boolean DEFAULT true NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT chk_quota_policy_chars_per_token_positive CHECK ((chars_per_token > 0)),
    CONSTRAINT chk_quota_policy_context_budget_ratio CHECK (((context_budget_ratio >= (0)::double precision) AND (context_budget_ratio <= (1)::double precision))),
    CONSTRAINT chk_quota_policy_input_chars_positive CHECK ((input_chars_per_loc > 0)),
    CONSTRAINT chk_quota_policy_input_rate_non_negative CHECK ((input_cost_per_million_tokens_usd >= (0)::double precision)),
    CONSTRAINT chk_quota_policy_loc_budget_ratio CHECK (((loc_budget_ratio >= (0)::double precision) AND (loc_budget_ratio <= (1)::double precision))),
    CONSTRAINT chk_quota_policy_ops_reserved_ratio CHECK (((ops_reserved_ratio >= (0)::double precision) AND (ops_reserved_ratio <= (1)::double precision))),
    CONSTRAINT chk_quota_policy_output_chars_positive CHECK ((output_chars_per_loc > 0)),
    CONSTRAINT chk_quota_policy_output_rate_non_negative CHECK ((output_cost_per_million_tokens_usd >= (0)::double precision)),
    CONSTRAINT chk_quota_policy_ratio_sum CHECK ((abs((((loc_budget_ratio + context_budget_ratio) + ops_reserved_ratio) - (1.0)::double precision)) <= (0.000001)::double precision)),
    CONSTRAINT chk_quota_policy_rounding_scale CHECK (((rounding_scale >= 0) AND (rounding_scale <= 12)))
);


--
-- Name: quota_policy_catalog_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.quota_policy_catalog_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: quota_policy_catalog_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.quota_policy_catalog_id_seq OWNED BY public.quota_policy_catalog.id;


--
-- Name: recent_activity; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.recent_activity (
    id integer NOT NULL,
    activity_type character varying(50) NOT NULL,
    event_data jsonb DEFAULT '{}'::jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT now(),
    review_id bigint,
    org_id bigint DEFAULT 1 NOT NULL
);


--
-- Name: recent_activity_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.recent_activity_id_seq
    AS integer
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: recent_activity_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.recent_activity_id_seq OWNED BY public.recent_activity.id;


--
-- Name: repo_security_standards; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.repo_security_standards (
    org_id bigint NOT NULL,
    repository_id bigint NOT NULL,
    standard_id bigint NOT NULL,
    mode text NOT NULL,
    updated_by bigint,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT repo_security_standards_mode_check CHECK ((mode = ANY (ARRAY['inherit'::text, 'enabled'::text, 'disabled'::text])))
);


--
-- Name: repositories; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.repositories (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    connector_id bigint NOT NULL,
    provider text NOT NULL,
    provider_repo_id text NOT NULL,
    full_name text NOT NULL,
    name text NOT NULL,
    web_url text NOT NULL,
    clone_url text,
    ssh_url text,
    default_branch text,
    is_private boolean DEFAULT true NOT NULL,
    description text,
    last_synced_at timestamp with time zone,
    last_sync_status text DEFAULT 'pending'::text NOT NULL,
    last_sync_error text,
    metadata jsonb DEFAULT '{}'::jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    settings jsonb DEFAULT '{}'::jsonb NOT NULL,
    CONSTRAINT repositories_last_sync_status_check CHECK ((last_sync_status = ANY (ARRAY['pending'::text, 'ok'::text, 'error'::text])))
);


--
-- Name: TABLE repositories; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON TABLE public.repositories IS 'Canonical repository per connector, discovered from a provider (GitHub/GitLab) and kept in sync via webhook + periodic reconciliation.';


--
-- Name: COLUMN repositories.provider_repo_id; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.repositories.provider_repo_id IS 'Stable external repository id as reported by the provider API (string form).';


--
-- Name: COLUMN repositories.last_sync_status; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.repositories.last_sync_status IS 'Outcome of the most recent sync attempt for this repository.';


--
-- Name: COLUMN repositories.settings; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.repositories.settings IS 'User-configured per-repository behavioral preferences (e.g. PR-only static analysis tool overrides under settings->''tools'').';


--
-- Name: repositories_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.repositories_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: repositories_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.repositories_id_seq OWNED BY public.repositories.id;


--
-- Name: repository_relations; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.repository_relations (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    repository_id bigint NOT NULL,
    related_repository_id bigint NOT NULL,
    created_by bigint,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT ck_repository_relations_ordered CHECK ((repository_id < related_repository_id))
);


--
-- Name: TABLE repository_relations; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON TABLE public.repository_relations IS 'Admin-declared "related repo" links used to build cross-repo blast-radius context (see docs/multi-repo-blast-radius-plan.md). Stored directionally (one row per declared pair) but read symmetrically by callers. Both repository_id and related_repository_id must belong to org_id - enforced in the API handler, not just by this schema, since a FK alone cannot check that both repos share the same org.';


--
-- Name: COLUMN repository_relations.created_by; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.repository_relations.created_by IS 'The user who added this relation, for display/audit context; NULL if the user was later deleted.';


--
-- Name: repository_relations_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.repository_relations_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: repository_relations_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.repository_relations_id_seq OWNED BY public.repository_relations.id;


--
-- Name: review_commits; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.review_commits (
    id bigint NOT NULL,
    review_id bigint NOT NULL,
    org_id bigint NOT NULL,
    repository_id bigint,
    ref character varying(160) NOT NULL,
    ref_type text DEFAULT 'commit'::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    message text,
    CONSTRAINT review_commits_ref_type_check CHECK ((ref_type = ANY (ARRAY['commit'::text, 'range'::text])))
);


--
-- Name: TABLE review_commits; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON TABLE public.review_commits IS 'Commit identifiers covered by a given review run. A review may cover zero (staged/working diff), one, or many commits. When a --range review is submitted, both the expanded individual commit SHAs and the literal range expression are stored, so later lookups match whichever identifier form the caller supplies. Matched for CI lookups by exact (org_id, ref) string equality only -- no ancestry computation.';


--
-- Name: COLUMN review_commits.ref; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.review_commits.ref IS 'A full commit SHA, or a literal "<from>..<to>" range expression as submitted by the caller.';


--
-- Name: review_commits_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.review_commits_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: review_commits_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.review_commits_id_seq OWNED BY public.review_commits.id;


--
-- Name: review_events; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.review_events (
    id bigint NOT NULL,
    review_id bigint NOT NULL,
    org_id bigint NOT NULL,
    ts timestamp with time zone DEFAULT now() NOT NULL,
    event_type text NOT NULL,
    level text,
    batch_id text,
    data jsonb NOT NULL
);


--
-- Name: review_events_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.review_events_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: review_events_id_seq1; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.review_events_id_seq1
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: review_events_id_seq1; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.review_events_id_seq1 OWNED BY public.review_events.id;


--
-- Name: review_feedback; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.review_feedback (
    id bigint NOT NULL,
    org_id bigint DEFAULT 1 NOT NULL,
    review_id bigint,
    ai_comment_id bigint,
    vote_type character varying(10) NOT NULL,
    tags text[],
    feedback_text text,
    comment_content text,
    code_excerpt text,
    file_path text,
    severity character varying(50),
    source_type character varying(20) DEFAULT 'comment'::character varying NOT NULL,
    lrc_version character varying(50),
    created_at timestamp with time zone DEFAULT now(),
    retracted_at timestamp with time zone,
    CONSTRAINT review_feedback_source_check CHECK (((source_type)::text = ANY (ARRAY[('comment'::character varying)::text, ('pr_level'::character varying)::text, ('slideshow'::character varying)::text, ('general'::character varying)::text]))),
    CONSTRAINT review_feedback_vote_check CHECK (((vote_type)::text = ANY (ARRAY[('up'::character varying)::text, ('down'::character varying)::text])))
);


--
-- Name: review_feedback_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.review_feedback_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: review_feedback_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.review_feedback_id_seq OWNED BY public.review_feedback.id;


--
-- Name: review_outcomes; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.review_outcomes (
    id bigint NOT NULL,
    review_id bigint NOT NULL,
    org_id bigint NOT NULL,
    reported_by_user_id bigint,
    outcome_type text NOT NULL,
    source text NOT NULL,
    reason text NOT NULL,
    detail jsonb DEFAULT '{}'::jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT review_outcomes_outcome_type_check CHECK ((outcome_type = ANY (ARRAY['revert'::text, 'incident'::text, 'confirmed_safe'::text]))),
    CONSTRAINT review_outcomes_source_check CHECK ((source = ANY (ARRAY['webhook'::text, 'manual'::text, 'ci'::text, 'test'::text, 'sentry'::text, 'newrelic'::text, 'datadog'::text])))
);


--
-- Name: review_outcomes_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.review_outcomes_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: review_outcomes_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.review_outcomes_id_seq OWNED BY public.review_outcomes.id;


--
-- Name: review_policy_log; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.review_policy_log (
    id bigint NOT NULL,
    review_id bigint NOT NULL,
    org_id bigint NOT NULL,
    stage text NOT NULL,
    verdict text NOT NULL,
    detail jsonb DEFAULT '{}'::jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);


--
-- Name: review_policy_log_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.review_policy_log_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: review_policy_log_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.review_policy_log_id_seq OWNED BY public.review_policy_log.id;


--
-- Name: review_policy_overrides; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.review_policy_overrides (
    id bigint NOT NULL,
    review_id bigint NOT NULL,
    org_id bigint NOT NULL,
    actor_user_id bigint NOT NULL,
    original_verdict text NOT NULL,
    forced_verdict text NOT NULL,
    reason text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);


--
-- Name: review_policy_overrides_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.review_policy_overrides_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: review_policy_overrides_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.review_policy_overrides_id_seq OWNED BY public.review_policy_overrides.id;


--
-- Name: review_security_findings; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.review_security_findings (
    id bigint NOT NULL,
    review_id bigint NOT NULL,
    org_id bigint NOT NULL,
    comment_id bigint,
    file_path text DEFAULT ''::text NOT NULL,
    line_number integer DEFAULT 0 NOT NULL,
    cwe_id integer NOT NULL,
    control_id bigint,
    standard_id bigint,
    severity text DEFAULT 'info'::text NOT NULL,
    confidence integer,
    source text DEFAULT 'llm'::text NOT NULL,
    rule_id text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT review_security_findings_source_check CHECK ((source = ANY (ARRAY['llm'::text, 'sast'::text])))
);


--
-- Name: review_security_findings_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.review_security_findings_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: review_security_findings_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.review_security_findings_id_seq OWNED BY public.review_security_findings.id;


--
-- Name: review_share_links; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.review_share_links (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    review_id bigint NOT NULL,
    token_hash text NOT NULL,
    created_by_user_id bigint NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    expires_at timestamp with time zone,
    revoked_at timestamp with time zone,
    revoked_by_user_id bigint,
    last_viewed_at timestamp with time zone,
    view_count bigint DEFAULT 0 NOT NULL,
    token_encrypted text
);


--
-- Name: review_share_links_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.review_share_links_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: review_share_links_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.review_share_links_id_seq OWNED BY public.review_share_links.id;


--
-- Name: reviews; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.reviews (
    id bigint NOT NULL,
    repository character varying(255) NOT NULL,
    branch character varying(255),
    commit_hash character varying(255),
    pr_mr_url text,
    connector_id bigint,
    status character varying(50) DEFAULT 'created'::character varying NOT NULL,
    trigger_type character varying(50) DEFAULT 'manual'::character varying NOT NULL,
    user_email character varying(255),
    provider character varying(100),
    created_at timestamp with time zone DEFAULT now(),
    started_at timestamp with time zone,
    completed_at timestamp with time zone,
    metadata jsonb DEFAULT '{}'::jsonb,
    org_id bigint DEFAULT 1 NOT NULL,
    mr_title text,
    author_name text,
    author_username text,
    friendly_name text,
    pull_request_id bigint,
    first_finding_notified_at timestamp with time zone,
    CONSTRAINT reviews_status_check CHECK (((status)::text = ANY (ARRAY[('created'::character varying)::text, ('in_progress'::character varying)::text, ('completed'::character varying)::text, ('failed'::character varying)::text])))
);


--
-- Name: COLUMN reviews.pull_request_id; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.reviews.pull_request_id IS 'Canonical pull_requests row this review run belongs to, if known. Nullable for reviews triggered by raw URL or predating this column.';


--
-- Name: reviews_backup_20260806; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.reviews_backup_20260806 (
    id bigint,
    user_email character varying(255),
    org_id bigint
);


--
-- Name: reviews_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.reviews_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: reviews_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.reviews_id_seq OWNED BY public.reviews.id;


--
-- Name: risk_factor_overrides; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.risk_factor_overrides (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    feature_category text NOT NULL,
    multiplier double precision DEFAULT 1.0 NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);


--
-- Name: risk_factor_overrides_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.risk_factor_overrides_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: risk_factor_overrides_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.risk_factor_overrides_id_seq OWNED BY public.risk_factor_overrides.id;


--
-- Name: risk_feature_snapshots; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.risk_feature_snapshots (
    id bigint NOT NULL,
    review_id bigint NOT NULL,
    org_id bigint NOT NULL,
    model_version integer NOT NULL,
    features jsonb NOT NULL,
    score double precision NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);


--
-- Name: risk_feature_snapshots_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.risk_feature_snapshots_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: risk_feature_snapshots_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.risk_feature_snapshots_id_seq OWNED BY public.risk_feature_snapshots.id;


--
-- Name: risk_model_versions; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.risk_model_versions (
    id bigint NOT NULL,
    org_id bigint,
    version integer NOT NULL,
    weights_json jsonb NOT NULL,
    trained_at timestamp with time zone DEFAULT now() NOT NULL,
    training_sample_count integer DEFAULT 0 NOT NULL,
    holdout_auc double precision,
    update_kind text NOT NULL,
    is_active boolean DEFAULT false NOT NULL,
    CONSTRAINT risk_model_versions_update_kind_check CHECK ((update_kind = ANY (ARRAY['seed'::text, 'online_update'::text, 'batch_refit'::text])))
);


--
-- Name: risk_model_versions_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.risk_model_versions_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: risk_model_versions_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.risk_model_versions_id_seq OWNED BY public.risk_model_versions.id;


--
-- Name: river_client; Type: TABLE; Schema: public; Owner: -
--

CREATE UNLOGGED TABLE public.river_client (
    id text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    metadata jsonb DEFAULT '{}'::jsonb NOT NULL,
    paused_at timestamp with time zone,
    updated_at timestamp with time zone NOT NULL,
    CONSTRAINT name_length CHECK (((char_length(id) > 0) AND (char_length(id) < 128)))
);


--
-- Name: river_client_queue; Type: TABLE; Schema: public; Owner: -
--

CREATE UNLOGGED TABLE public.river_client_queue (
    river_client_id text NOT NULL,
    name text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    max_workers bigint DEFAULT 0 NOT NULL,
    metadata jsonb DEFAULT '{}'::jsonb NOT NULL,
    num_jobs_completed bigint DEFAULT 0 NOT NULL,
    num_jobs_running bigint DEFAULT 0 NOT NULL,
    updated_at timestamp with time zone NOT NULL,
    CONSTRAINT name_length CHECK (((char_length(name) > 0) AND (char_length(name) < 128))),
    CONSTRAINT num_jobs_completed_zero_or_positive CHECK ((num_jobs_completed >= 0)),
    CONSTRAINT num_jobs_running_zero_or_positive CHECK ((num_jobs_running >= 0))
);


--
-- Name: river_job_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.river_job_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: river_job; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.river_job (
    id bigint DEFAULT nextval('public.river_job_id_seq'::regclass) NOT NULL,
    args jsonb DEFAULT '{}'::jsonb NOT NULL,
    attempt smallint DEFAULT 0 NOT NULL,
    attempted_at timestamp with time zone,
    attempted_by text[],
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    errors jsonb[],
    finalized_at timestamp with time zone,
    kind text NOT NULL,
    max_attempts smallint DEFAULT 3 NOT NULL,
    metadata jsonb DEFAULT '{}'::jsonb NOT NULL,
    priority smallint DEFAULT 1 NOT NULL,
    queue text DEFAULT 'default'::text NOT NULL,
    state public.river_job_state DEFAULT 'available'::public.river_job_state NOT NULL,
    scheduled_at timestamp with time zone DEFAULT now() NOT NULL,
    tags character varying(255)[] DEFAULT '{}'::character varying[],
    unique_key bytea,
    unique_states bit(8)
);


--
-- Name: river_leader; Type: TABLE; Schema: public; Owner: -
--

CREATE UNLOGGED TABLE public.river_leader (
    elected_at timestamp with time zone NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    leader_id text NOT NULL,
    name text DEFAULT 'default'::text NOT NULL,
    CONSTRAINT leader_id_length CHECK (((char_length(leader_id) > 0) AND (char_length(leader_id) < 128))),
    CONSTRAINT name_length CHECK ((name = 'default'::text))
);


--
-- Name: river_migration; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.river_migration (
    line text NOT NULL,
    version bigint NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT line_length CHECK (((char_length(line) > 0) AND (char_length(line) < 128))),
    CONSTRAINT version_gte_1 CHECK ((version >= 1))
);


--
-- Name: river_queue; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.river_queue (
    name text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    metadata jsonb DEFAULT '{}'::jsonb NOT NULL,
    paused_at timestamp with time zone,
    updated_at timestamp with time zone NOT NULL
);


--
-- Name: roles; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.roles (
    id bigint NOT NULL,
    name character varying(50) NOT NULL,
    created_at timestamp with time zone DEFAULT now(),
    updated_at timestamp with time zone DEFAULT now()
);


--
-- Name: roles_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.roles_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: roles_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.roles_id_seq OWNED BY public.roles.id;


--
-- Name: scan_certificates; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.scan_certificates (
    id uuid NOT NULL,
    org_id bigint NOT NULL,
    review_id bigint NOT NULL,
    content_hash text NOT NULL,
    payload jsonb NOT NULL,
    signature text NOT NULL,
    key_id text NOT NULL,
    issued_by bigint,
    issued_at timestamp with time zone DEFAULT now() NOT NULL
);


--
-- Name: scheduled_review_configs; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.scheduled_review_configs (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    repository_id bigint NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    cron_expression text DEFAULT '0 9 * * *'::text NOT NULL,
    default_branch text,
    last_synced_sha text,
    last_run_at timestamp with time zone,
    next_run_at timestamp with time zone DEFAULT now() NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);


--
-- Name: TABLE scheduled_review_configs; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON TABLE public.scheduled_review_configs IS 'Per-repo configuration for periodic default-branch reviews';


--
-- Name: COLUMN scheduled_review_configs.repository_id; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.scheduled_review_configs.repository_id IS 'One config per repo - the repositories row already carries full_name/connector_id/org_id, so those are joined rather than duplicated here';


--
-- Name: COLUMN scheduled_review_configs.cron_expression; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.scheduled_review_configs.cron_expression IS 'Standard 5-field cron expression (UTC) - the frontend converts the user''s local time before sending';


--
-- Name: COLUMN scheduled_review_configs.last_synced_sha; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.scheduled_review_configs.last_synced_sha IS 'Checkpoint SHA used as the base for the next scheduled diff';


--
-- Name: scheduled_review_configs_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.scheduled_review_configs_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: scheduled_review_configs_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.scheduled_review_configs_id_seq OWNED BY public.scheduled_review_configs.id;


--
-- Name: scheduled_review_runs; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.scheduled_review_runs (
    id bigint NOT NULL,
    config_id bigint NOT NULL,
    review_id bigint,
    outcome text NOT NULL,
    branch text,
    base_sha text,
    head_sha text,
    commit_count integer DEFAULT 0 NOT NULL,
    error_message text,
    started_at timestamp with time zone DEFAULT now() NOT NULL,
    completed_at timestamp with time zone,
    CONSTRAINT scheduled_review_runs_outcome_check CHECK ((outcome = ANY (ARRAY['reviewed'::text, 'no_changes'::text, 'failed'::text, 'skipped_unsupported_provider'::text, 'quota_blocked'::text])))
);


--
-- Name: TABLE scheduled_review_runs; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON TABLE public.scheduled_review_runs IS 'One row per scheduler attempt (not per successful review) - lets the UI show "did it run, and what happened" even for cron ticks that found nothing to review. repository_id/org_id are deliberately not stored here - derive via config_id, same pattern as scheduled_review_configs itself not duplicating repositories.full_name/connector_id.';


--
-- Name: COLUMN scheduled_review_runs.review_id; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.scheduled_review_runs.review_id IS 'Set only when outcome = reviewed; the actual AI review record this run produced. Issue/severity counts live on the review itself, not duplicated here.';


--
-- Name: scheduled_review_runs_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.scheduled_review_runs_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: scheduled_review_runs_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.scheduled_review_runs_id_seq OWNED BY public.scheduled_review_runs.id;


--
-- Name: schema_migrations; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.schema_migrations (
    version character varying NOT NULL
);


--
-- Name: scim_tokens; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.scim_tokens (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    token_hash character varying(64) NOT NULL,
    token_prefix character varying(16) NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    expires_at timestamp with time zone,
    revoked_at timestamp with time zone,
    created_by_user_id bigint
);


--
-- Name: scim_tokens_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.scim_tokens_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: scim_tokens_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.scim_tokens_id_seq OWNED BY public.scim_tokens.id;


--
-- Name: security_catalog_releases; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.security_catalog_releases (
    id bigint NOT NULL,
    version text NOT NULL,
    content_sha256 text NOT NULL,
    source text NOT NULL,
    standards jsonb NOT NULL,
    loaded_by bigint,
    loaded_at timestamp with time zone DEFAULT now() NOT NULL
);


--
-- Name: security_catalog_releases_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.security_catalog_releases_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: security_catalog_releases_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.security_catalog_releases_id_seq OWNED BY public.security_catalog_releases.id;


--
-- Name: security_controls; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.security_controls (
    id bigint NOT NULL,
    standard_id bigint NOT NULL,
    control_ref text NOT NULL,
    title text NOT NULL,
    source_url text NOT NULL
);


--
-- Name: security_controls_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.security_controls_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: security_controls_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.security_controls_id_seq OWNED BY public.security_controls.id;


--
-- Name: security_cwe_controls; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.security_cwe_controls (
    cwe_id integer NOT NULL,
    control_id bigint NOT NULL,
    mapping_basis text NOT NULL,
    derivation_note text DEFAULT ''::text NOT NULL,
    mapping_source text NOT NULL,
    mapping_version text NOT NULL,
    vetted_at timestamp with time zone NOT NULL,
    vetted_by text NOT NULL,
    CONSTRAINT security_cwe_controls_mapping_basis_check CHECK ((mapping_basis = ANY (ARRAY['official'::text, 'derived'::text])))
);


--
-- Name: security_finding_triage; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.security_finding_triage (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    review_id bigint NOT NULL,
    file_path text DEFAULT ''::text NOT NULL,
    line_number integer DEFAULT 0 NOT NULL,
    cwe_id integer NOT NULL,
    status text NOT NULL,
    reason text NOT NULL,
    actor_user_id bigint NOT NULL,
    actor_email text NOT NULL,
    actor_name text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT security_finding_triage_reason_check CHECK ((length(btrim(reason)) > 0)),
    CONSTRAINT security_finding_triage_status_check CHECK ((status = ANY (ARRAY['false_positive'::text, 'open'::text])))
);


--
-- Name: security_finding_triage_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.security_finding_triage_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: security_finding_triage_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.security_finding_triage_id_seq OWNED BY public.security_finding_triage.id;


--
-- Name: security_standards; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.security_standards (
    id bigint NOT NULL,
    slug text NOT NULL,
    name text NOT NULL,
    version text NOT NULL,
    publisher text NOT NULL,
    source_url text NOT NULL,
    coverage text NOT NULL,
    is_active boolean DEFAULT true NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT security_standards_coverage_check CHECK ((coverage = ANY (ARRAY['full'::text, 'partial'::text])))
);


--
-- Name: security_standards_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.security_standards_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: security_standards_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.security_standards_id_seq OWNED BY public.security_standards.id;


--
-- Name: sentry_file_signals; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.sentry_file_signals (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    repository_id bigint NOT NULL,
    file_path text NOT NULL,
    function_name text,
    window_start timestamp with time zone NOT NULL,
    window_end timestamp with time zone NOT NULL,
    error_count integer DEFAULT 0 NOT NULL,
    error_rate double precision DEFAULT 0 NOT NULL,
    blast_radius double precision DEFAULT 0 NOT NULL,
    p95_latency_ms double precision,
    avg_breadcrumb_depth double precision DEFAULT 0 NOT NULL,
    seer_fixability double precision DEFAULT 0 NOT NULL,
    seer_priority text,
    regression_flag boolean DEFAULT false NOT NULL,
    sentry_issue_url text,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);


--
-- Name: TABLE sentry_file_signals; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON TABLE public.sentry_file_signals IS 'Rolling-window per-file/function production signals pulled from Sentry (error rate, blast radius, Seer fixability/priority), consumed as extra risk-model features and surfaced on the review as a best-effort artifact.';


--
-- Name: sentry_file_signals_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.sentry_file_signals_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: sentry_file_signals_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.sentry_file_signals_id_seq OWNED BY public.sentry_file_signals.id;


--
-- Name: sentry_project_links; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.sentry_project_links (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    repository_id bigint NOT NULL,
    sentry_project_slug text NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    backfill_status text DEFAULT 'pending'::text NOT NULL,
    backfill_error text,
    backfill_started_at timestamp with time zone,
    backfill_finished_at timestamp with time zone,
    events_imported integer DEFAULT 0 NOT NULL,
    prs_matched integer DEFAULT 0 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT sentry_project_links_backfill_status_check CHECK ((backfill_status = ANY (ARRAY['pending'::text, 'running'::text, 'done'::text, 'error'::text])))
);


--
-- Name: TABLE sentry_project_links; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON TABLE public.sentry_project_links IS 'Maps a LiveReview repository to a Sentry project slug, plus the backfill job state for that repo (repository_id UNIQUE: one Sentry project per repo).';


--
-- Name: sentry_project_links_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.sentry_project_links_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: sentry_project_links_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.sentry_project_links_id_seq OWNED BY public.sentry_project_links.id;


--
-- Name: sso_identities; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.sso_identities (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    user_id bigint NOT NULL,
    provider_type character varying(16) NOT NULL,
    subject character varying(512) NOT NULL,
    oidc_refresh_token_enc text,
    last_checked_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT sso_identities_provider_type_check CHECK (((provider_type)::text = ANY (ARRAY[('oidc'::character varying)::text, ('saml'::character varying)::text])))
);


--
-- Name: sso_identities_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.sso_identities_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: sso_identities_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.sso_identities_id_seq OWNED BY public.sso_identities.id;


--
-- Name: subscription_payments; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.subscription_payments (
    id bigint NOT NULL,
    subscription_id bigint,
    razorpay_payment_id character varying(255) NOT NULL,
    razorpay_order_id character varying(255),
    razorpay_invoice_id character varying(255),
    amount bigint NOT NULL,
    currency character varying(10) DEFAULT 'INR'::character varying NOT NULL,
    status character varying(50) NOT NULL,
    method character varying(50),
    authorized_at timestamp with time zone,
    captured_at timestamp with time zone,
    failed_at timestamp with time zone,
    refunded_at timestamp with time zone,
    razorpay_data jsonb,
    error_code character varying(100),
    error_description text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    captured boolean DEFAULT false NOT NULL
);


--
-- Name: TABLE subscription_payments; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON TABLE public.subscription_payments IS 'Complete history of all payments for subscriptions';


--
-- Name: COLUMN subscription_payments.amount; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.subscription_payments.amount IS 'Amount in smallest currency unit (paise for INR)';


--
-- Name: COLUMN subscription_payments.status; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.subscription_payments.status IS 'Payment status: authorized, captured, failed, refunded';


--
-- Name: COLUMN subscription_payments.captured; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.subscription_payments.captured IS 'Whether the payment has been captured (true) or just authorized (false)';


--
-- Name: subscription_payments_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.subscription_payments_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: subscription_payments_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.subscription_payments_id_seq OWNED BY public.subscription_payments.id;


--
-- Name: subscriptions; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.subscriptions (
    id bigint NOT NULL,
    razorpay_subscription_id character varying(255) NOT NULL,
    razorpay_plan_id character varying(255) NOT NULL,
    owner_user_id bigint NOT NULL,
    plan_type character varying(50) NOT NULL,
    quantity integer NOT NULL,
    assigned_seats integer DEFAULT 0 NOT NULL,
    status character varying(50) NOT NULL,
    current_period_start timestamp with time zone,
    current_period_end timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    activated_at timestamp with time zone,
    cancelled_at timestamp with time zone,
    expired_at timestamp with time zone,
    razorpay_data jsonb,
    org_id bigint,
    license_expires_at timestamp with time zone,
    notes jsonb,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    last_payment_id character varying(255),
    last_payment_status character varying(50),
    last_payment_received_at timestamp with time zone,
    payment_verified boolean DEFAULT false NOT NULL,
    cancel_at_period_end boolean DEFAULT false,
    short_url character varying(500),
    CONSTRAINT valid_assigned_seats CHECK (((assigned_seats >= 0) AND (assigned_seats <= quantity))),
    CONSTRAINT valid_quantity CHECK ((quantity > 0))
);


--
-- Name: COLUMN subscriptions.last_payment_id; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.subscriptions.last_payment_id IS 'Razorpay payment ID from most recent payment';


--
-- Name: COLUMN subscriptions.last_payment_status; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.subscriptions.last_payment_status IS 'Status of last payment: authorized, captured, failed, refunded';


--
-- Name: COLUMN subscriptions.last_payment_received_at; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.subscriptions.last_payment_received_at IS 'Timestamp when payment was actually received (captured)';


--
-- Name: COLUMN subscriptions.payment_verified; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.subscriptions.payment_verified IS 'Whether any payment has been successfully received for this subscription';


--
-- Name: COLUMN subscriptions.short_url; Type: COMMENT; Schema: public; Owner: -
--

COMMENT ON COLUMN public.subscriptions.short_url IS 'Razorpay public link for customers to manage subscription (no login required)';


--
-- Name: subscriptions_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.subscriptions_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: subscriptions_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.subscriptions_id_seq OWNED BY public.subscriptions.id;


--
-- Name: system_default_ai_configs; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.system_default_ai_configs (
    id integer NOT NULL,
    tier_name character varying(64) NOT NULL,
    provider_name character varying(64) NOT NULL,
    model_name character varying(128) NOT NULL,
    master_api_key text NOT NULL,
    is_active boolean DEFAULT true,
    created_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP,
    updated_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP,
    gcp_location text,
    label text,
    updated_by_user_id bigint
);


--
-- Name: system_default_ai_configs_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.system_default_ai_configs_id_seq
    AS integer
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: system_default_ai_configs_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.system_default_ai_configs_id_seq OWNED BY public.system_default_ai_configs.id;


--
-- Name: system_settings; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.system_settings (
    name character varying(255) NOT NULL,
    data jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP,
    updated_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP
);


--
-- Name: trial_eligibility; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.trial_eligibility (
    id bigint NOT NULL,
    normalized_email character varying(255) NOT NULL,
    first_user_id bigint,
    first_org_id bigint,
    first_subscription_id bigint,
    first_plan_code character varying(64),
    reservation_token character varying(128),
    reservation_expires_at timestamp with time zone,
    reserved_user_id bigint,
    reserved_org_id bigint,
    reserved_plan_code character varying(64),
    consumed boolean DEFAULT false NOT NULL,
    consumed_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT chk_trial_eligibility_consumed_window CHECK ((((consumed = true) AND (consumed_at IS NOT NULL)) OR (consumed = false))),
    CONSTRAINT chk_trial_eligibility_email_lowercase CHECK (((normalized_email)::text = lower((normalized_email)::text))),
    CONSTRAINT chk_trial_eligibility_reservation_pair CHECK ((((reservation_token IS NULL) AND (reservation_expires_at IS NULL)) OR ((reservation_token IS NOT NULL) AND (reservation_expires_at IS NOT NULL))))
);


--
-- Name: trial_eligibility_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.trial_eligibility_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: trial_eligibility_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.trial_eligibility_id_seq OWNED BY public.trial_eligibility.id;


--
-- Name: upgrade_payment_attempts; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.upgrade_payment_attempts (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    preview_token_sha256 character(64) NOT NULL,
    from_plan_code character varying(64) NOT NULL,
    to_plan_code character varying(64) NOT NULL,
    amount_cents bigint NOT NULL,
    currency character varying(16) NOT NULL,
    razorpay_mode character varying(16) NOT NULL,
    razorpay_order_id character varying(255) NOT NULL,
    razorpay_payment_id character varying(255),
    status character varying(64) DEFAULT 'prepared'::character varying NOT NULL,
    execute_idempotency_key character varying(255),
    execute_response jsonb,
    error_code character varying(128),
    error_reason character varying(255),
    error_description text,
    error_source character varying(128),
    error_step character varying(128),
    prepared_at timestamp with time zone DEFAULT now() NOT NULL,
    payment_failed_at timestamp with time zone,
    payment_captured_at timestamp with time zone,
    executed_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    upgrade_request_id character varying(36),
    CONSTRAINT chk_upgrade_payment_attempts_amount_non_negative CHECK ((amount_cents >= 0)),
    CONSTRAINT chk_upgrade_payment_attempts_status CHECK (((status)::text = ANY (ARRAY[('prepared'::character varying)::text, ('payment_failed'::character varying)::text, ('payment_captured'::character varying)::text, ('execute_applied'::character varying)::text])))
);


--
-- Name: upgrade_payment_attempts_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.upgrade_payment_attempts_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: upgrade_payment_attempts_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.upgrade_payment_attempts_id_seq OWNED BY public.upgrade_payment_attempts.id;


--
-- Name: upgrade_replacement_cutovers; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.upgrade_replacement_cutovers (
    id bigint NOT NULL,
    upgrade_request_id character varying(36) NOT NULL,
    org_id bigint NOT NULL,
    owner_user_id bigint NOT NULL,
    old_local_subscription_id bigint NOT NULL,
    old_razorpay_subscription_id character varying(255) CONSTRAINT upgrade_replacement_cutover_old_razorpay_subscription__not_null NOT NULL,
    replacement_local_subscription_id bigint,
    replacement_razorpay_subscription_id character varying(255),
    target_plan_code character varying(64) NOT NULL,
    target_quantity integer NOT NULL,
    currency character varying(16) NOT NULL,
    cutover_at timestamp with time zone NOT NULL,
    old_cancellation_scheduled boolean DEFAULT false CONSTRAINT upgrade_replacement_cutover_old_cancellation_scheduled_not_null NOT NULL,
    status character varying(64) DEFAULT 'pending_provisioning'::character varying NOT NULL,
    retry_count integer DEFAULT 0 NOT NULL,
    next_retry_at timestamp with time zone,
    last_error text,
    last_attempted_at timestamp with time zone,
    resolved_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT chk_upgrade_replacement_cutovers_retry_non_negative CHECK ((retry_count >= 0)),
    CONSTRAINT chk_upgrade_replacement_cutovers_status CHECK (((status)::text = ANY (ARRAY[('pending_provisioning'::character varying)::text, ('replacement_created'::character varying)::text, ('old_cancellation_scheduled'::character varying)::text, ('retry_pending'::character varying)::text, ('manual_review_required'::character varying)::text, ('completed'::character varying)::text]))),
    CONSTRAINT chk_upgrade_replacement_cutovers_target_quantity_positive CHECK ((target_quantity > 0))
);


--
-- Name: upgrade_replacement_cutovers_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.upgrade_replacement_cutovers_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: upgrade_replacement_cutovers_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.upgrade_replacement_cutovers_id_seq OWNED BY public.upgrade_replacement_cutovers.id;


--
-- Name: upgrade_request_events_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.upgrade_request_events_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: upgrade_requests; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.upgrade_requests (
    id bigint NOT NULL,
    upgrade_request_id character varying(36) NOT NULL,
    org_id bigint NOT NULL,
    actor_user_id bigint NOT NULL,
    from_plan_code character varying(64) NOT NULL,
    to_plan_code character varying(64) NOT NULL,
    expected_amount_cents bigint NOT NULL,
    currency character varying(16) NOT NULL,
    preview_token_sha256 character(64) NOT NULL,
    razorpay_mode character varying(16),
    razorpay_order_id character varying(255),
    razorpay_payment_id character varying(255),
    local_subscription_id bigint,
    razorpay_subscription_id character varying(255),
    target_quantity integer,
    payment_capture_confirmed boolean DEFAULT false NOT NULL,
    payment_capture_confirmed_at timestamp with time zone,
    subscription_change_confirmed boolean DEFAULT false NOT NULL,
    subscription_change_confirmed_at timestamp with time zone,
    plan_grant_applied boolean DEFAULT false NOT NULL,
    plan_grant_applied_at timestamp with time zone,
    current_status character varying(64) DEFAULT 'created'::character varying NOT NULL,
    failure_reason text,
    resolved_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    customer_state character varying(64),
    action_needed_at timestamp with time zone,
    last_customer_state_change_at timestamp with time zone,
    CONSTRAINT chk_upgrade_requests_amount_non_negative CHECK ((expected_amount_cents >= 0)),
    CONSTRAINT chk_upgrade_requests_customer_state CHECK (((customer_state IS NULL) OR ((customer_state)::text = ANY (ARRAY[('processing'::character varying)::text, ('action_needed'::character varying)::text, ('resolved'::character varying)::text, ('failed'::character varying)::text])))),
    CONSTRAINT chk_upgrade_requests_status CHECK (((current_status)::text = ANY (ARRAY[('created'::character varying)::text, ('payment_order_created'::character varying)::text, ('waiting_for_capture'::character varying)::text, ('payment_capture_confirmed'::character varying)::text, ('subscription_update_requested'::character varying)::text, ('waiting_for_subscription_confirm'::character varying)::text, ('subscription_change_confirmed'::character varying)::text, ('reconciliation_retrying'::character varying)::text, ('manual_review_required'::character varying)::text, ('resolved'::character varying)::text, ('failed'::character varying)::text])))
);


--
-- Name: upgrade_requests_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.upgrade_requests_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: upgrade_requests_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.upgrade_requests_id_seq OWNED BY public.upgrade_requests.id;


--
-- Name: user_identities; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.user_identities (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    user_id bigint NOT NULL,
    kind text NOT NULL,
    value text NOT NULL,
    created_by bigint,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT user_identities_kind_check CHECK ((kind = ANY (ARRAY['email'::text, 'username'::text])))
);


--
-- Name: user_identities_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.user_identities_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: user_identities_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.user_identities_id_seq OWNED BY public.user_identities.id;


--
-- Name: user_management_audit; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.user_management_audit (
    id bigint NOT NULL,
    org_id bigint NOT NULL,
    target_user_id bigint NOT NULL,
    performed_by_user_id bigint NOT NULL,
    action character varying(50) NOT NULL,
    details jsonb DEFAULT '{}'::jsonb,
    created_at timestamp without time zone DEFAULT now() NOT NULL
);


--
-- Name: user_management_audit_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.user_management_audit_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: user_management_audit_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.user_management_audit_id_seq OWNED BY public.user_management_audit.id;


--
-- Name: user_notification_preferences; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.user_notification_preferences (
    user_id bigint NOT NULL,
    notify_first_finding boolean DEFAULT true NOT NULL,
    notify_completion boolean DEFAULT true NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);


--
-- Name: user_role_history; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.user_role_history (
    id bigint NOT NULL,
    user_id bigint NOT NULL,
    org_id bigint NOT NULL,
    old_role_id bigint,
    new_role_id bigint NOT NULL,
    changed_by_user_id bigint NOT NULL,
    reason text,
    created_at timestamp without time zone DEFAULT now() NOT NULL
);


--
-- Name: user_role_history_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.user_role_history_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: user_role_history_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.user_role_history_id_seq OWNED BY public.user_role_history.id;


--
-- Name: user_roles; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.user_roles (
    user_id bigint NOT NULL,
    role_id bigint NOT NULL,
    org_id bigint NOT NULL,
    created_at timestamp with time zone DEFAULT now(),
    updated_at timestamp with time zone DEFAULT now(),
    plan_type character varying(50) DEFAULT 'free'::character varying NOT NULL,
    license_expires_at timestamp with time zone,
    active_subscription_id bigint
);


--
-- Name: users; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.users (
    id bigint NOT NULL,
    email character varying(255) NOT NULL,
    password_hash character varying(255) NOT NULL,
    created_at timestamp with time zone DEFAULT now(),
    updated_at timestamp with time zone DEFAULT now(),
    first_name character varying(100),
    last_name character varying(100),
    is_active boolean DEFAULT true NOT NULL,
    last_login_at timestamp without time zone,
    created_by_user_id bigint,
    deactivated_at timestamp without time zone,
    deactivated_by_user_id bigint,
    password_reset_required boolean DEFAULT false NOT NULL,
    onboarding_api_key text,
    last_cli_used_at timestamp with time zone,
    default_org_id bigint,
    review_level integer DEFAULT 1 NOT NULL,
    time_zone text
);


--
-- Name: users_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.users_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: users_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.users_id_seq OWNED BY public.users.id;


--
-- Name: webhook_registry; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.webhook_registry (
    id integer NOT NULL,
    provider text NOT NULL,
    provider_project_id text NOT NULL,
    project_name text NOT NULL,
    project_full_name text NOT NULL,
    webhook_id text NOT NULL,
    webhook_url text NOT NULL,
    webhook_secret text,
    webhook_name text,
    events text,
    status text,
    last_verified_at timestamp without time zone,
    created_at timestamp without time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    updated_at timestamp without time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    integration_token_id bigint,
    org_id bigint DEFAULT 1 NOT NULL
);


--
-- Name: webhook_registry_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.webhook_registry_id_seq
    AS integer
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: webhook_registry_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.webhook_registry_id_seq OWNED BY public.webhook_registry.id;


--
-- Name: audit_events_2026_10; Type: TABLE ATTACH; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events ATTACH PARTITION public.audit_events_2026_10 FOR VALUES FROM ('2026-10-01 00:00:00+00') TO ('2026-11-01 00:00:00+00');


--
-- Name: audit_events_2026_11; Type: TABLE ATTACH; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events ATTACH PARTITION public.audit_events_2026_11 FOR VALUES FROM ('2026-11-01 00:00:00+00') TO ('2026-12-01 00:00:00+00');


--
-- Name: audit_events_2026_12; Type: TABLE ATTACH; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events ATTACH PARTITION public.audit_events_2026_12 FOR VALUES FROM ('2026-12-01 00:00:00+00') TO ('2027-01-01 00:00:00+00');


--
-- Name: audit_events_2027_01; Type: TABLE ATTACH; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events ATTACH PARTITION public.audit_events_2027_01 FOR VALUES FROM ('2027-01-01 00:00:00+00') TO ('2027-02-01 00:00:00+00');


--
-- Name: audit_events_2027_02; Type: TABLE ATTACH; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events ATTACH PARTITION public.audit_events_2027_02 FOR VALUES FROM ('2027-02-01 00:00:00+00') TO ('2027-03-01 00:00:00+00');


--
-- Name: audit_events_2027_03; Type: TABLE ATTACH; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events ATTACH PARTITION public.audit_events_2027_03 FOR VALUES FROM ('2027-03-01 00:00:00+00') TO ('2027-04-01 00:00:00+00');


--
-- Name: audit_events_2027_04; Type: TABLE ATTACH; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events ATTACH PARTITION public.audit_events_2027_04 FOR VALUES FROM ('2027-04-01 00:00:00+00') TO ('2027-05-01 00:00:00+00');


--
-- Name: audit_events_2027_05; Type: TABLE ATTACH; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events ATTACH PARTITION public.audit_events_2027_05 FOR VALUES FROM ('2027-05-01 00:00:00+00') TO ('2027-06-01 00:00:00+00');


--
-- Name: audit_events_2027_06; Type: TABLE ATTACH; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events ATTACH PARTITION public.audit_events_2027_06 FOR VALUES FROM ('2027-06-01 00:00:00+00') TO ('2027-07-01 00:00:00+00');


--
-- Name: audit_events_2027_07; Type: TABLE ATTACH; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events ATTACH PARTITION public.audit_events_2027_07 FOR VALUES FROM ('2027-07-01 00:00:00+00') TO ('2027-08-01 00:00:00+00');


--
-- Name: audit_events_2027_08; Type: TABLE ATTACH; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events ATTACH PARTITION public.audit_events_2027_08 FOR VALUES FROM ('2027-08-01 00:00:00+00') TO ('2027-09-01 00:00:00+00');


--
-- Name: audit_events_2027_09; Type: TABLE ATTACH; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events ATTACH PARTITION public.audit_events_2027_09 FOR VALUES FROM ('2027-09-01 00:00:00+00') TO ('2027-10-01 00:00:00+00');


--
-- Name: audit_events_2027_10; Type: TABLE ATTACH; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events ATTACH PARTITION public.audit_events_2027_10 FOR VALUES FROM ('2027-10-01 00:00:00+00') TO ('2027-11-01 00:00:00+00');


--
-- Name: audit_events_2027_11; Type: TABLE ATTACH; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events ATTACH PARTITION public.audit_events_2027_11 FOR VALUES FROM ('2027-11-01 00:00:00+00') TO ('2027-12-01 00:00:00+00');


--
-- Name: audit_events_2027_12; Type: TABLE ATTACH; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events ATTACH PARTITION public.audit_events_2027_12 FOR VALUES FROM ('2027-12-01 00:00:00+00') TO ('2028-01-01 00:00:00+00');


--
-- Name: audit_events_2028_01; Type: TABLE ATTACH; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events ATTACH PARTITION public.audit_events_2028_01 FOR VALUES FROM ('2028-01-01 00:00:00+00') TO ('2028-02-01 00:00:00+00');


--
-- Name: audit_events_default; Type: TABLE ATTACH; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events ATTACH PARTITION public.audit_events_default DEFAULT;


--
-- Name: ai_comments id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.ai_comments ALTER COLUMN id SET DEFAULT nextval('public.ai_comments_id_seq'::regclass);


--
-- Name: ai_connectors id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.ai_connectors ALTER COLUMN id SET DEFAULT nextval('public.ai_connectors_id_seq'::regclass);


--
-- Name: ai_models id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.ai_models ALTER COLUMN id SET DEFAULT nextval('public.ai_models_id_seq'::regclass);


--
-- Name: api_keys id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.api_keys ALTER COLUMN id SET DEFAULT nextval('public.api_keys_id_seq'::regclass);


--
-- Name: appsumo_deliveries id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.appsumo_deliveries ALTER COLUMN id SET DEFAULT nextval('public.appsumo_deliveries_id_seq'::regclass);


--
-- Name: appsumo_webhook_events id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.appsumo_webhook_events ALTER COLUMN id SET DEFAULT nextval('public.appsumo_webhook_events_id_seq'::regclass);


--
-- Name: audit_events id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events ALTER COLUMN id SET DEFAULT nextval('public.audit_events_id_seq'::regclass);


--
-- Name: auth_tokens id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.auth_tokens ALTER COLUMN id SET DEFAULT nextval('public.auth_tokens_id_seq'::regclass);


--
-- Name: auto_approve_policies id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.auto_approve_policies ALTER COLUMN id SET DEFAULT nextval('public.auto_approve_policies_id_seq'::regclass);


--
-- Name: billing_notification_outbox id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.billing_notification_outbox ALTER COLUMN id SET DEFAULT nextval('public.billing_notification_outbox_id_seq'::regclass);


--
-- Name: blast_radius_hunks id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.blast_radius_hunks ALTER COLUMN id SET DEFAULT nextval('public.blast_radius_hunks_id_seq'::regclass);


--
-- Name: chat_charts id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.chat_charts ALTER COLUMN id SET DEFAULT nextval('public.chat_charts_id_seq'::regclass);


--
-- Name: chat_conversations id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.chat_conversations ALTER COLUMN id SET DEFAULT nextval('public.chat_conversations_id_seq'::regclass);


--
-- Name: chat_files id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.chat_files ALTER COLUMN id SET DEFAULT nextval('public.chat_files_id_seq'::regclass);


--
-- Name: chat_messages id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.chat_messages ALTER COLUMN id SET DEFAULT nextval('public.chat_messages_id_seq'::regclass);


--
-- Name: ci_rulesets id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.ci_rulesets ALTER COLUMN id SET DEFAULT nextval('public.ci_rulesets_id_seq'::regclass);


--
-- Name: datadog_service_links id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.datadog_service_links ALTER COLUMN id SET DEFAULT nextval('public.datadog_service_links_id_seq'::regclass);


--
-- Name: datadog_signals id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.datadog_signals ALTER COLUMN id SET DEFAULT nextval('public.datadog_signals_id_seq'::regclass);


--
-- Name: instance_details id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.instance_details ALTER COLUMN id SET DEFAULT nextval('public.instance_details_id_seq'::regclass);


--
-- Name: integration_tokens id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.integration_tokens ALTER COLUMN id SET DEFAULT nextval('public.integration_tokens_id_seq'::regclass);


--
-- Name: license_log id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.license_log ALTER COLUMN id SET DEFAULT nextval('public.license_log_id_seq'::regclass);


--
-- Name: license_seat_assignments id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.license_seat_assignments ALTER COLUMN id SET DEFAULT nextval('public.license_seat_assignments_id_seq'::regclass);


--
-- Name: loc_lifecycle_log id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.loc_lifecycle_log ALTER COLUMN id SET DEFAULT nextval('public.loc_lifecycle_log_id_seq'::regclass);


--
-- Name: loc_usage_ledger id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.loc_usage_ledger ALTER COLUMN id SET DEFAULT nextval('public.loc_usage_ledger_id_seq'::regclass);


--
-- Name: newrelic_entity_links id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.newrelic_entity_links ALTER COLUMN id SET DEFAULT nextval('public.newrelic_entity_links_id_seq'::regclass);


--
-- Name: newrelic_signals id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.newrelic_signals ALTER COLUMN id SET DEFAULT nextval('public.newrelic_signals_id_seq'::regclass);


--
-- Name: org_billing_state id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_billing_state ALTER COLUMN id SET DEFAULT nextval('public.org_billing_state_id_seq'::regclass);


--
-- Name: org_billing_state_audit id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_billing_state_audit ALTER COLUMN id SET DEFAULT nextval('public.org_billing_state_audit_id_seq'::regclass);


--
-- Name: org_datadog_configs id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_datadog_configs ALTER COLUMN id SET DEFAULT nextval('public.org_datadog_configs_id_seq'::regclass);


--
-- Name: org_discord_configs id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_discord_configs ALTER COLUMN id SET DEFAULT nextval('public.org_discord_configs_id_seq'::regclass);


--
-- Name: org_newrelic_configs id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_newrelic_configs ALTER COLUMN id SET DEFAULT nextval('public.org_newrelic_configs_id_seq'::regclass);


--
-- Name: org_sentry_configs id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_sentry_configs ALTER COLUMN id SET DEFAULT nextval('public.org_sentry_configs_id_seq'::regclass);


--
-- Name: org_slack_configs id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_slack_configs ALTER COLUMN id SET DEFAULT nextval('public.org_slack_configs_id_seq'::regclass);


--
-- Name: org_sso_configs id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_sso_configs ALTER COLUMN id SET DEFAULT nextval('public.org_sso_configs_id_seq'::regclass);


--
-- Name: org_teams_configs id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_teams_configs ALTER COLUMN id SET DEFAULT nextval('public.org_teams_configs_id_seq'::regclass);


--
-- Name: orgs id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.orgs ALTER COLUMN id SET DEFAULT nextval('public.orgs_id_seq'::regclass);


--
-- Name: plan_catalog id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.plan_catalog ALTER COLUMN id SET DEFAULT nextval('public.plan_catalog_id_seq'::regclass);


--
-- Name: prompt_application_context id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.prompt_application_context ALTER COLUMN id SET DEFAULT nextval('public.prompt_application_context_id_seq'::regclass);


--
-- Name: prompt_chunks id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.prompt_chunks ALTER COLUMN id SET DEFAULT nextval('public.prompt_chunks_id_seq'::regclass);


--
-- Name: pull_requests id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.pull_requests ALTER COLUMN id SET DEFAULT nextval('public.pull_requests_id_seq'::regclass);


--
-- Name: push_subscriptions id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.push_subscriptions ALTER COLUMN id SET DEFAULT nextval('public.push_subscriptions_id_seq'::regclass);


--
-- Name: quota_batch_settlements id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.quota_batch_settlements ALTER COLUMN id SET DEFAULT nextval('public.quota_batch_settlements_id_seq'::regclass);


--
-- Name: quota_operation_aggregates id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.quota_operation_aggregates ALTER COLUMN id SET DEFAULT nextval('public.quota_operation_aggregates_id_seq'::regclass);


--
-- Name: quota_policy_catalog id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.quota_policy_catalog ALTER COLUMN id SET DEFAULT nextval('public.quota_policy_catalog_id_seq'::regclass);


--
-- Name: recent_activity id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.recent_activity ALTER COLUMN id SET DEFAULT nextval('public.recent_activity_id_seq'::regclass);


--
-- Name: repositories id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.repositories ALTER COLUMN id SET DEFAULT nextval('public.repositories_id_seq'::regclass);


--
-- Name: repository_relations id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.repository_relations ALTER COLUMN id SET DEFAULT nextval('public.repository_relations_id_seq'::regclass);


--
-- Name: review_commits id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_commits ALTER COLUMN id SET DEFAULT nextval('public.review_commits_id_seq'::regclass);


--
-- Name: review_events id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_events ALTER COLUMN id SET DEFAULT nextval('public.review_events_id_seq1'::regclass);


--
-- Name: review_feedback id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_feedback ALTER COLUMN id SET DEFAULT nextval('public.review_feedback_id_seq'::regclass);


--
-- Name: review_outcomes id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_outcomes ALTER COLUMN id SET DEFAULT nextval('public.review_outcomes_id_seq'::regclass);


--
-- Name: review_policy_log id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_policy_log ALTER COLUMN id SET DEFAULT nextval('public.review_policy_log_id_seq'::regclass);


--
-- Name: review_policy_overrides id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_policy_overrides ALTER COLUMN id SET DEFAULT nextval('public.review_policy_overrides_id_seq'::regclass);


--
-- Name: review_security_findings id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_security_findings ALTER COLUMN id SET DEFAULT nextval('public.review_security_findings_id_seq'::regclass);


--
-- Name: review_share_links id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_share_links ALTER COLUMN id SET DEFAULT nextval('public.review_share_links_id_seq'::regclass);


--
-- Name: reviews id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.reviews ALTER COLUMN id SET DEFAULT nextval('public.reviews_id_seq'::regclass);


--
-- Name: risk_factor_overrides id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.risk_factor_overrides ALTER COLUMN id SET DEFAULT nextval('public.risk_factor_overrides_id_seq'::regclass);


--
-- Name: risk_feature_snapshots id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.risk_feature_snapshots ALTER COLUMN id SET DEFAULT nextval('public.risk_feature_snapshots_id_seq'::regclass);


--
-- Name: risk_model_versions id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.risk_model_versions ALTER COLUMN id SET DEFAULT nextval('public.risk_model_versions_id_seq'::regclass);


--
-- Name: roles id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.roles ALTER COLUMN id SET DEFAULT nextval('public.roles_id_seq'::regclass);


--
-- Name: scheduled_review_configs id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.scheduled_review_configs ALTER COLUMN id SET DEFAULT nextval('public.scheduled_review_configs_id_seq'::regclass);


--
-- Name: scheduled_review_runs id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.scheduled_review_runs ALTER COLUMN id SET DEFAULT nextval('public.scheduled_review_runs_id_seq'::regclass);


--
-- Name: scim_tokens id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.scim_tokens ALTER COLUMN id SET DEFAULT nextval('public.scim_tokens_id_seq'::regclass);


--
-- Name: security_catalog_releases id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.security_catalog_releases ALTER COLUMN id SET DEFAULT nextval('public.security_catalog_releases_id_seq'::regclass);


--
-- Name: security_controls id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.security_controls ALTER COLUMN id SET DEFAULT nextval('public.security_controls_id_seq'::regclass);


--
-- Name: security_finding_triage id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.security_finding_triage ALTER COLUMN id SET DEFAULT nextval('public.security_finding_triage_id_seq'::regclass);


--
-- Name: security_standards id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.security_standards ALTER COLUMN id SET DEFAULT nextval('public.security_standards_id_seq'::regclass);


--
-- Name: sentry_file_signals id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.sentry_file_signals ALTER COLUMN id SET DEFAULT nextval('public.sentry_file_signals_id_seq'::regclass);


--
-- Name: sentry_project_links id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.sentry_project_links ALTER COLUMN id SET DEFAULT nextval('public.sentry_project_links_id_seq'::regclass);


--
-- Name: sso_identities id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.sso_identities ALTER COLUMN id SET DEFAULT nextval('public.sso_identities_id_seq'::regclass);


--
-- Name: subscription_payments id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.subscription_payments ALTER COLUMN id SET DEFAULT nextval('public.subscription_payments_id_seq'::regclass);


--
-- Name: subscriptions id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.subscriptions ALTER COLUMN id SET DEFAULT nextval('public.subscriptions_id_seq'::regclass);


--
-- Name: system_default_ai_configs id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.system_default_ai_configs ALTER COLUMN id SET DEFAULT nextval('public.system_default_ai_configs_id_seq'::regclass);


--
-- Name: trial_eligibility id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.trial_eligibility ALTER COLUMN id SET DEFAULT nextval('public.trial_eligibility_id_seq'::regclass);


--
-- Name: upgrade_payment_attempts id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.upgrade_payment_attempts ALTER COLUMN id SET DEFAULT nextval('public.upgrade_payment_attempts_id_seq'::regclass);


--
-- Name: upgrade_replacement_cutovers id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.upgrade_replacement_cutovers ALTER COLUMN id SET DEFAULT nextval('public.upgrade_replacement_cutovers_id_seq'::regclass);


--
-- Name: upgrade_requests id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.upgrade_requests ALTER COLUMN id SET DEFAULT nextval('public.upgrade_requests_id_seq'::regclass);


--
-- Name: user_identities id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.user_identities ALTER COLUMN id SET DEFAULT nextval('public.user_identities_id_seq'::regclass);


--
-- Name: user_management_audit id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.user_management_audit ALTER COLUMN id SET DEFAULT nextval('public.user_management_audit_id_seq'::regclass);


--
-- Name: user_role_history id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.user_role_history ALTER COLUMN id SET DEFAULT nextval('public.user_role_history_id_seq'::regclass);


--
-- Name: users id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.users ALTER COLUMN id SET DEFAULT nextval('public.users_id_seq'::regclass);


--
-- Name: webhook_registry id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.webhook_registry ALTER COLUMN id SET DEFAULT nextval('public.webhook_registry_id_seq'::regclass);


--
-- Name: ai_comments ai_comments_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.ai_comments
    ADD CONSTRAINT ai_comments_pkey PRIMARY KEY (id);


--
-- Name: ai_connectors ai_connectors_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.ai_connectors
    ADD CONSTRAINT ai_connectors_pkey PRIMARY KEY (id);


--
-- Name: ai_models ai_models_model_id_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.ai_models
    ADD CONSTRAINT ai_models_model_id_key UNIQUE (model_id);


--
-- Name: ai_models ai_models_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.ai_models
    ADD CONSTRAINT ai_models_pkey PRIMARY KEY (id);


--
-- Name: api_keys api_keys_key_hash_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.api_keys
    ADD CONSTRAINT api_keys_key_hash_key UNIQUE (key_hash);


--
-- Name: api_keys api_keys_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.api_keys
    ADD CONSTRAINT api_keys_pkey PRIMARY KEY (id);


--
-- Name: appsumo_deliveries appsumo_deliveries_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.appsumo_deliveries
    ADD CONSTRAINT appsumo_deliveries_pkey PRIMARY KEY (id);


--
-- Name: appsumo_licenses appsumo_licenses_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.appsumo_licenses
    ADD CONSTRAINT appsumo_licenses_pkey PRIMARY KEY (license_key);


--
-- Name: appsumo_redemptions appsumo_redemptions_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.appsumo_redemptions
    ADD CONSTRAINT appsumo_redemptions_pkey PRIMARY KEY (token_hash);


--
-- Name: appsumo_webhook_events appsumo_webhook_events_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.appsumo_webhook_events
    ADD CONSTRAINT appsumo_webhook_events_pkey PRIMARY KEY (id);


--
-- Name: audit_archives audit_archives_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_archives
    ADD CONSTRAINT audit_archives_pkey PRIMARY KEY (org_id, month);


--
-- Name: audit_events audit_events_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events
    ADD CONSTRAINT audit_events_pkey PRIMARY KEY (id, occurred_at);


--
-- Name: audit_events_2026_10 audit_events_2026_10_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events_2026_10
    ADD CONSTRAINT audit_events_2026_10_pkey PRIMARY KEY (id, occurred_at);


--
-- Name: audit_events_2026_11 audit_events_2026_11_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events_2026_11
    ADD CONSTRAINT audit_events_2026_11_pkey PRIMARY KEY (id, occurred_at);


--
-- Name: audit_events_2026_12 audit_events_2026_12_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events_2026_12
    ADD CONSTRAINT audit_events_2026_12_pkey PRIMARY KEY (id, occurred_at);


--
-- Name: audit_events_2027_01 audit_events_2027_01_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events_2027_01
    ADD CONSTRAINT audit_events_2027_01_pkey PRIMARY KEY (id, occurred_at);


--
-- Name: audit_events_2027_02 audit_events_2027_02_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events_2027_02
    ADD CONSTRAINT audit_events_2027_02_pkey PRIMARY KEY (id, occurred_at);


--
-- Name: audit_events_2027_03 audit_events_2027_03_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events_2027_03
    ADD CONSTRAINT audit_events_2027_03_pkey PRIMARY KEY (id, occurred_at);


--
-- Name: audit_events_2027_04 audit_events_2027_04_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events_2027_04
    ADD CONSTRAINT audit_events_2027_04_pkey PRIMARY KEY (id, occurred_at);


--
-- Name: audit_events_2027_05 audit_events_2027_05_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events_2027_05
    ADD CONSTRAINT audit_events_2027_05_pkey PRIMARY KEY (id, occurred_at);


--
-- Name: audit_events_2027_06 audit_events_2027_06_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events_2027_06
    ADD CONSTRAINT audit_events_2027_06_pkey PRIMARY KEY (id, occurred_at);


--
-- Name: audit_events_2027_07 audit_events_2027_07_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events_2027_07
    ADD CONSTRAINT audit_events_2027_07_pkey PRIMARY KEY (id, occurred_at);


--
-- Name: audit_events_2027_08 audit_events_2027_08_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events_2027_08
    ADD CONSTRAINT audit_events_2027_08_pkey PRIMARY KEY (id, occurred_at);


--
-- Name: audit_events_2027_09 audit_events_2027_09_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events_2027_09
    ADD CONSTRAINT audit_events_2027_09_pkey PRIMARY KEY (id, occurred_at);


--
-- Name: audit_events_2027_10 audit_events_2027_10_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events_2027_10
    ADD CONSTRAINT audit_events_2027_10_pkey PRIMARY KEY (id, occurred_at);


--
-- Name: audit_events_2027_11 audit_events_2027_11_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events_2027_11
    ADD CONSTRAINT audit_events_2027_11_pkey PRIMARY KEY (id, occurred_at);


--
-- Name: audit_events_2027_12 audit_events_2027_12_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events_2027_12
    ADD CONSTRAINT audit_events_2027_12_pkey PRIMARY KEY (id, occurred_at);


--
-- Name: audit_events_2028_01 audit_events_2028_01_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events_2028_01
    ADD CONSTRAINT audit_events_2028_01_pkey PRIMARY KEY (id, occurred_at);


--
-- Name: audit_events_default audit_events_default_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.audit_events_default
    ADD CONSTRAINT audit_events_default_pkey PRIMARY KEY (id, occurred_at);


--
-- Name: auth_tokens auth_tokens_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.auth_tokens
    ADD CONSTRAINT auth_tokens_pkey PRIMARY KEY (id);


--
-- Name: auto_approve_policies auto_approve_policies_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.auto_approve_policies
    ADD CONSTRAINT auto_approve_policies_pkey PRIMARY KEY (id);


--
-- Name: billing_notification_outbox billing_notification_outbox_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.billing_notification_outbox
    ADD CONSTRAINT billing_notification_outbox_pkey PRIMARY KEY (id);


--
-- Name: blast_radius_hunks blast_radius_hunks_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.blast_radius_hunks
    ADD CONSTRAINT blast_radius_hunks_pkey PRIMARY KEY (id);


--
-- Name: chat_charts chat_charts_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.chat_charts
    ADD CONSTRAINT chat_charts_pkey PRIMARY KEY (id);


--
-- Name: chat_conversations chat_conversations_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.chat_conversations
    ADD CONSTRAINT chat_conversations_pkey PRIMARY KEY (id);


--
-- Name: chat_files chat_files_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.chat_files
    ADD CONSTRAINT chat_files_pkey PRIMARY KEY (id);


--
-- Name: chat_messages chat_messages_conversation_id_turn_seq_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.chat_messages
    ADD CONSTRAINT chat_messages_conversation_id_turn_seq_key UNIQUE (conversation_id, turn_seq);


--
-- Name: chat_messages chat_messages_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.chat_messages
    ADD CONSTRAINT chat_messages_pkey PRIMARY KEY (id);


--
-- Name: ci_rulesets ci_rulesets_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.ci_rulesets
    ADD CONSTRAINT ci_rulesets_pkey PRIMARY KEY (id);


--
-- Name: dashboard_cache dashboard_cache_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.dashboard_cache
    ADD CONSTRAINT dashboard_cache_pkey PRIMARY KEY (org_id);


--
-- Name: datadog_service_links datadog_service_links_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.datadog_service_links
    ADD CONSTRAINT datadog_service_links_pkey PRIMARY KEY (id);


--
-- Name: datadog_signals datadog_signals_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.datadog_signals
    ADD CONSTRAINT datadog_signals_pkey PRIMARY KEY (id);


--
-- Name: instance_details instance_details_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.instance_details
    ADD CONSTRAINT instance_details_pkey PRIMARY KEY (id);


--
-- Name: integration_tokens integration_tokens_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.integration_tokens
    ADD CONSTRAINT integration_tokens_pkey PRIMARY KEY (id);


--
-- Name: learning_events learning_events_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.learning_events
    ADD CONSTRAINT learning_events_pkey PRIMARY KEY (id);


--
-- Name: learnings learnings_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.learnings
    ADD CONSTRAINT learnings_pkey PRIMARY KEY (id);


--
-- Name: learnings learnings_short_id_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.learnings
    ADD CONSTRAINT learnings_short_id_key UNIQUE (short_id);


--
-- Name: license_log license_log_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.license_log
    ADD CONSTRAINT license_log_pkey PRIMARY KEY (id);


--
-- Name: license_log license_log_razorpay_event_id_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.license_log
    ADD CONSTRAINT license_log_razorpay_event_id_key UNIQUE (razorpay_event_id);


--
-- Name: license_seat_assignments license_seat_assignments_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.license_seat_assignments
    ADD CONSTRAINT license_seat_assignments_pkey PRIMARY KEY (id);


--
-- Name: license_state license_state_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.license_state
    ADD CONSTRAINT license_state_pkey PRIMARY KEY (id);


--
-- Name: loc_lifecycle_log loc_lifecycle_log_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.loc_lifecycle_log
    ADD CONSTRAINT loc_lifecycle_log_pkey PRIMARY KEY (id);


--
-- Name: loc_usage_ledger loc_usage_ledger_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.loc_usage_ledger
    ADD CONSTRAINT loc_usage_ledger_pkey PRIMARY KEY (id);


--
-- Name: newrelic_entity_links newrelic_entity_links_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.newrelic_entity_links
    ADD CONSTRAINT newrelic_entity_links_pkey PRIMARY KEY (id);


--
-- Name: newrelic_signals newrelic_signals_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.newrelic_signals
    ADD CONSTRAINT newrelic_signals_pkey PRIMARY KEY (id);


--
-- Name: org_billing_state_audit org_billing_state_audit_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_billing_state_audit
    ADD CONSTRAINT org_billing_state_audit_pkey PRIMARY KEY (id);


--
-- Name: org_billing_state org_billing_state_org_id_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_billing_state
    ADD CONSTRAINT org_billing_state_org_id_key UNIQUE (org_id);


--
-- Name: org_billing_state org_billing_state_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_billing_state
    ADD CONSTRAINT org_billing_state_pkey PRIMARY KEY (id);


--
-- Name: org_datadog_configs org_datadog_configs_org_id_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_datadog_configs
    ADD CONSTRAINT org_datadog_configs_org_id_key UNIQUE (org_id);


--
-- Name: org_datadog_configs org_datadog_configs_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_datadog_configs
    ADD CONSTRAINT org_datadog_configs_pkey PRIMARY KEY (id);


--
-- Name: org_discord_configs org_discord_configs_org_id_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_discord_configs
    ADD CONSTRAINT org_discord_configs_org_id_key UNIQUE (org_id);


--
-- Name: org_discord_configs org_discord_configs_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_discord_configs
    ADD CONSTRAINT org_discord_configs_pkey PRIMARY KEY (id);


--
-- Name: org_newrelic_configs org_newrelic_configs_org_id_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_newrelic_configs
    ADD CONSTRAINT org_newrelic_configs_org_id_key UNIQUE (org_id);


--
-- Name: org_newrelic_configs org_newrelic_configs_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_newrelic_configs
    ADD CONSTRAINT org_newrelic_configs_pkey PRIMARY KEY (id);


--
-- Name: org_review_ai_settings org_review_ai_settings_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_review_ai_settings
    ADD CONSTRAINT org_review_ai_settings_pkey PRIMARY KEY (org_id);


--
-- Name: org_security_standards org_security_standards_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_security_standards
    ADD CONSTRAINT org_security_standards_pkey PRIMARY KEY (org_id, standard_id);


--
-- Name: org_sentry_configs org_sentry_configs_org_id_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_sentry_configs
    ADD CONSTRAINT org_sentry_configs_org_id_key UNIQUE (org_id);


--
-- Name: org_sentry_configs org_sentry_configs_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_sentry_configs
    ADD CONSTRAINT org_sentry_configs_pkey PRIMARY KEY (id);


--
-- Name: org_share_settings org_share_settings_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_share_settings
    ADD CONSTRAINT org_share_settings_pkey PRIMARY KEY (org_id);


--
-- Name: org_slack_configs org_slack_configs_org_id_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_slack_configs
    ADD CONSTRAINT org_slack_configs_org_id_key UNIQUE (org_id);


--
-- Name: org_slack_configs org_slack_configs_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_slack_configs
    ADD CONSTRAINT org_slack_configs_pkey PRIMARY KEY (id);


--
-- Name: org_sso_configs org_sso_configs_org_id_provider_type_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_sso_configs
    ADD CONSTRAINT org_sso_configs_org_id_provider_type_key UNIQUE (org_id, provider_type);


--
-- Name: org_sso_configs org_sso_configs_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_sso_configs
    ADD CONSTRAINT org_sso_configs_pkey PRIMARY KEY (id);


--
-- Name: org_teams_configs org_teams_configs_org_id_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_teams_configs
    ADD CONSTRAINT org_teams_configs_org_id_key UNIQUE (org_id);


--
-- Name: org_teams_configs org_teams_configs_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_teams_configs
    ADD CONSTRAINT org_teams_configs_pkey PRIMARY KEY (id);


--
-- Name: orgs orgs_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.orgs
    ADD CONSTRAINT orgs_pkey PRIMARY KEY (id);


--
-- Name: plan_catalog plan_catalog_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.plan_catalog
    ADD CONSTRAINT plan_catalog_pkey PRIMARY KEY (id);


--
-- Name: plan_catalog plan_catalog_plan_code_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.plan_catalog
    ADD CONSTRAINT plan_catalog_plan_code_key UNIQUE (plan_code);


--
-- Name: prompt_application_context prompt_application_context_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.prompt_application_context
    ADD CONSTRAINT prompt_application_context_pkey PRIMARY KEY (id);


--
-- Name: prompt_chunks prompt_chunks_application_context_id_prompt_key_variable_na_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.prompt_chunks
    ADD CONSTRAINT prompt_chunks_application_context_id_prompt_key_variable_na_key UNIQUE (application_context_id, prompt_key, variable_name, sequence_index);


--
-- Name: prompt_chunks prompt_chunks_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.prompt_chunks
    ADD CONSTRAINT prompt_chunks_pkey PRIMARY KEY (id);


--
-- Name: pull_requests pull_requests_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.pull_requests
    ADD CONSTRAINT pull_requests_pkey PRIMARY KEY (id);


--
-- Name: push_subscriptions push_subscriptions_endpoint_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.push_subscriptions
    ADD CONSTRAINT push_subscriptions_endpoint_key UNIQUE (endpoint);


--
-- Name: push_subscriptions push_subscriptions_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.push_subscriptions
    ADD CONSTRAINT push_subscriptions_pkey PRIMARY KEY (id);


--
-- Name: quota_batch_settlements quota_batch_settlements_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.quota_batch_settlements
    ADD CONSTRAINT quota_batch_settlements_pkey PRIMARY KEY (id);


--
-- Name: quota_operation_aggregates quota_operation_aggregates_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.quota_operation_aggregates
    ADD CONSTRAINT quota_operation_aggregates_pkey PRIMARY KEY (id);


--
-- Name: quota_policy_catalog quota_policy_catalog_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.quota_policy_catalog
    ADD CONSTRAINT quota_policy_catalog_pkey PRIMARY KEY (id);


--
-- Name: recent_activity recent_activity_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.recent_activity
    ADD CONSTRAINT recent_activity_pkey PRIMARY KEY (id);


--
-- Name: repo_security_standards repo_security_standards_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.repo_security_standards
    ADD CONSTRAINT repo_security_standards_pkey PRIMARY KEY (repository_id, standard_id);


--
-- Name: repositories repositories_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.repositories
    ADD CONSTRAINT repositories_pkey PRIMARY KEY (id);


--
-- Name: repository_relations repository_relations_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.repository_relations
    ADD CONSTRAINT repository_relations_pkey PRIMARY KEY (id);


--
-- Name: review_commits review_commits_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_commits
    ADD CONSTRAINT review_commits_pkey PRIMARY KEY (id);


--
-- Name: review_events review_events_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_events
    ADD CONSTRAINT review_events_pkey PRIMARY KEY (id);


--
-- Name: review_feedback review_feedback_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_feedback
    ADD CONSTRAINT review_feedback_pkey PRIMARY KEY (id);


--
-- Name: review_outcomes review_outcomes_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_outcomes
    ADD CONSTRAINT review_outcomes_pkey PRIMARY KEY (id);


--
-- Name: review_policy_log review_policy_log_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_policy_log
    ADD CONSTRAINT review_policy_log_pkey PRIMARY KEY (id);


--
-- Name: review_policy_overrides review_policy_overrides_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_policy_overrides
    ADD CONSTRAINT review_policy_overrides_pkey PRIMARY KEY (id);


--
-- Name: review_security_findings review_security_findings_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_security_findings
    ADD CONSTRAINT review_security_findings_pkey PRIMARY KEY (id);


--
-- Name: review_share_links review_share_links_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_share_links
    ADD CONSTRAINT review_share_links_pkey PRIMARY KEY (id);


--
-- Name: review_share_links review_share_links_token_hash_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_share_links
    ADD CONSTRAINT review_share_links_token_hash_key UNIQUE (token_hash);


--
-- Name: reviews reviews_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.reviews
    ADD CONSTRAINT reviews_pkey PRIMARY KEY (id);


--
-- Name: risk_factor_overrides risk_factor_overrides_org_id_feature_category_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.risk_factor_overrides
    ADD CONSTRAINT risk_factor_overrides_org_id_feature_category_key UNIQUE (org_id, feature_category);


--
-- Name: risk_factor_overrides risk_factor_overrides_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.risk_factor_overrides
    ADD CONSTRAINT risk_factor_overrides_pkey PRIMARY KEY (id);


--
-- Name: risk_feature_snapshots risk_feature_snapshots_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.risk_feature_snapshots
    ADD CONSTRAINT risk_feature_snapshots_pkey PRIMARY KEY (id);


--
-- Name: risk_model_versions risk_model_versions_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.risk_model_versions
    ADD CONSTRAINT risk_model_versions_pkey PRIMARY KEY (id);


--
-- Name: river_client river_client_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.river_client
    ADD CONSTRAINT river_client_pkey PRIMARY KEY (id);


--
-- Name: river_client_queue river_client_queue_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.river_client_queue
    ADD CONSTRAINT river_client_queue_pkey PRIMARY KEY (river_client_id, name);


--
-- Name: river_job river_job_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.river_job
    ADD CONSTRAINT river_job_pkey PRIMARY KEY (id);


--
-- Name: river_leader river_leader_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.river_leader
    ADD CONSTRAINT river_leader_pkey PRIMARY KEY (name);


--
-- Name: river_migration river_migration_pkey1; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.river_migration
    ADD CONSTRAINT river_migration_pkey1 PRIMARY KEY (line, version);


--
-- Name: river_queue river_queue_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.river_queue
    ADD CONSTRAINT river_queue_pkey PRIMARY KEY (name);


--
-- Name: roles roles_name_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.roles
    ADD CONSTRAINT roles_name_key UNIQUE (name);


--
-- Name: roles roles_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.roles
    ADD CONSTRAINT roles_pkey PRIMARY KEY (id);


--
-- Name: scan_certificates scan_certificates_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.scan_certificates
    ADD CONSTRAINT scan_certificates_pkey PRIMARY KEY (id);


--
-- Name: scheduled_review_configs scheduled_review_configs_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.scheduled_review_configs
    ADD CONSTRAINT scheduled_review_configs_pkey PRIMARY KEY (id);


--
-- Name: scheduled_review_configs scheduled_review_configs_repository_id_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.scheduled_review_configs
    ADD CONSTRAINT scheduled_review_configs_repository_id_key UNIQUE (repository_id);


--
-- Name: scheduled_review_runs scheduled_review_runs_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.scheduled_review_runs
    ADD CONSTRAINT scheduled_review_runs_pkey PRIMARY KEY (id);


--
-- Name: schema_migrations schema_migrations_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.schema_migrations
    ADD CONSTRAINT schema_migrations_pkey PRIMARY KEY (version);


--
-- Name: scim_tokens scim_tokens_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.scim_tokens
    ADD CONSTRAINT scim_tokens_pkey PRIMARY KEY (id);


--
-- Name: scim_tokens scim_tokens_token_hash_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.scim_tokens
    ADD CONSTRAINT scim_tokens_token_hash_key UNIQUE (token_hash);


--
-- Name: security_catalog_releases security_catalog_releases_content_sha256_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.security_catalog_releases
    ADD CONSTRAINT security_catalog_releases_content_sha256_key UNIQUE (content_sha256);


--
-- Name: security_catalog_releases security_catalog_releases_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.security_catalog_releases
    ADD CONSTRAINT security_catalog_releases_pkey PRIMARY KEY (id);


--
-- Name: security_controls security_controls_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.security_controls
    ADD CONSTRAINT security_controls_pkey PRIMARY KEY (id);


--
-- Name: security_controls security_controls_standard_id_control_ref_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.security_controls
    ADD CONSTRAINT security_controls_standard_id_control_ref_key UNIQUE (standard_id, control_ref);


--
-- Name: security_cwe_controls security_cwe_controls_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.security_cwe_controls
    ADD CONSTRAINT security_cwe_controls_pkey PRIMARY KEY (cwe_id, control_id);


--
-- Name: security_finding_triage security_finding_triage_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.security_finding_triage
    ADD CONSTRAINT security_finding_triage_pkey PRIMARY KEY (id);


--
-- Name: security_standards security_standards_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.security_standards
    ADD CONSTRAINT security_standards_pkey PRIMARY KEY (id);


--
-- Name: security_standards security_standards_slug_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.security_standards
    ADD CONSTRAINT security_standards_slug_key UNIQUE (slug);


--
-- Name: sentry_file_signals sentry_file_signals_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.sentry_file_signals
    ADD CONSTRAINT sentry_file_signals_pkey PRIMARY KEY (id);


--
-- Name: sentry_project_links sentry_project_links_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.sentry_project_links
    ADD CONSTRAINT sentry_project_links_pkey PRIMARY KEY (id);


--
-- Name: sentry_project_links sentry_project_links_repository_id_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.sentry_project_links
    ADD CONSTRAINT sentry_project_links_repository_id_key UNIQUE (repository_id);


--
-- Name: sso_identities sso_identities_org_id_provider_type_subject_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.sso_identities
    ADD CONSTRAINT sso_identities_org_id_provider_type_subject_key UNIQUE (org_id, provider_type, subject);


--
-- Name: sso_identities sso_identities_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.sso_identities
    ADD CONSTRAINT sso_identities_pkey PRIMARY KEY (id);


--
-- Name: subscription_payments subscription_payments_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.subscription_payments
    ADD CONSTRAINT subscription_payments_pkey PRIMARY KEY (id);


--
-- Name: subscription_payments subscription_payments_razorpay_payment_id_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.subscription_payments
    ADD CONSTRAINT subscription_payments_razorpay_payment_id_key UNIQUE (razorpay_payment_id);


--
-- Name: subscriptions subscriptions_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.subscriptions
    ADD CONSTRAINT subscriptions_pkey PRIMARY KEY (id);


--
-- Name: subscriptions subscriptions_razorpay_subscription_id_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.subscriptions
    ADD CONSTRAINT subscriptions_razorpay_subscription_id_key UNIQUE (razorpay_subscription_id);


--
-- Name: system_default_ai_configs system_default_ai_configs_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.system_default_ai_configs
    ADD CONSTRAINT system_default_ai_configs_pkey PRIMARY KEY (id);


--
-- Name: system_settings system_settings_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.system_settings
    ADD CONSTRAINT system_settings_pkey PRIMARY KEY (name);


--
-- Name: trial_eligibility trial_eligibility_normalized_email_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.trial_eligibility
    ADD CONSTRAINT trial_eligibility_normalized_email_key UNIQUE (normalized_email);


--
-- Name: trial_eligibility trial_eligibility_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.trial_eligibility
    ADD CONSTRAINT trial_eligibility_pkey PRIMARY KEY (id);


--
-- Name: upgrade_payment_attempts upgrade_payment_attempts_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.upgrade_payment_attempts
    ADD CONSTRAINT upgrade_payment_attempts_pkey PRIMARY KEY (id);


--
-- Name: upgrade_payment_attempts upgrade_payment_attempts_razorpay_order_id_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.upgrade_payment_attempts
    ADD CONSTRAINT upgrade_payment_attempts_razorpay_order_id_key UNIQUE (razorpay_order_id);


--
-- Name: upgrade_replacement_cutovers upgrade_replacement_cutovers_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.upgrade_replacement_cutovers
    ADD CONSTRAINT upgrade_replacement_cutovers_pkey PRIMARY KEY (id);


--
-- Name: upgrade_replacement_cutovers upgrade_replacement_cutovers_upgrade_request_id_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.upgrade_replacement_cutovers
    ADD CONSTRAINT upgrade_replacement_cutovers_upgrade_request_id_key UNIQUE (upgrade_request_id);


--
-- Name: upgrade_requests upgrade_requests_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.upgrade_requests
    ADD CONSTRAINT upgrade_requests_pkey PRIMARY KEY (id);


--
-- Name: upgrade_requests upgrade_requests_upgrade_request_id_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.upgrade_requests
    ADD CONSTRAINT upgrade_requests_upgrade_request_id_key UNIQUE (upgrade_request_id);


--
-- Name: appsumo_webhook_events uq_appsumo_webhook_events_delivery; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.appsumo_webhook_events
    ADD CONSTRAINT uq_appsumo_webhook_events_delivery UNIQUE (license_key, event, created_at_ms);


--
-- Name: billing_notification_outbox uq_billing_notification_outbox_dedupe; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.billing_notification_outbox
    ADD CONSTRAINT uq_billing_notification_outbox_dedupe UNIQUE (channel, dedupe_key);


--
-- Name: blast_radius_hunks uq_blast_radius_hunks_review_hunk; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.blast_radius_hunks
    ADD CONSTRAINT uq_blast_radius_hunks_review_hunk UNIQUE (review_id, file_path, new_start, new_lines);


--
-- Name: datadog_service_links uq_datadog_service_links_repo_service; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.datadog_service_links
    ADD CONSTRAINT uq_datadog_service_links_repo_service UNIQUE (repository_id, service_name, environment);


--
-- Name: loc_lifecycle_log uq_loc_lifecycle_org_event_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.loc_lifecycle_log
    ADD CONSTRAINT uq_loc_lifecycle_org_event_key UNIQUE (org_id, event_key);


--
-- Name: loc_usage_ledger uq_loc_usage_ledger_org_idempotency; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.loc_usage_ledger
    ADD CONSTRAINT uq_loc_usage_ledger_org_idempotency UNIQUE (org_id, idempotency_key);


--
-- Name: newrelic_entity_links uq_newrelic_entity_links_repo_entity; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.newrelic_entity_links
    ADD CONSTRAINT uq_newrelic_entity_links_repo_entity UNIQUE (repository_id, entity_guid);


--
-- Name: pull_requests uq_pull_requests_repo_provider_pr; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.pull_requests
    ADD CONSTRAINT uq_pull_requests_repo_provider_pr UNIQUE (repository_id, provider_pr_id);


--
-- Name: quota_batch_settlements uq_quota_batch_settlements_dedupe; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.quota_batch_settlements
    ADD CONSTRAINT uq_quota_batch_settlements_dedupe UNIQUE (org_id, idempotency_key, batch_index);


--
-- Name: quota_operation_aggregates uq_quota_operation_aggregates_dedupe; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.quota_operation_aggregates
    ADD CONSTRAINT uq_quota_operation_aggregates_dedupe UNIQUE (org_id, idempotency_key);


--
-- Name: quota_policy_catalog uq_quota_policy_catalog_plan_provider; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.quota_policy_catalog
    ADD CONSTRAINT uq_quota_policy_catalog_plan_provider UNIQUE (plan_code, provider_key);


--
-- Name: repositories uq_repositories_connector_provider_repo; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.repositories
    ADD CONSTRAINT uq_repositories_connector_provider_repo UNIQUE (connector_id, provider_repo_id);


--
-- Name: repository_relations uq_repository_relations_pair; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.repository_relations
    ADD CONSTRAINT uq_repository_relations_pair UNIQUE (repository_id, related_repository_id);


--
-- Name: review_commits uq_review_commits_review_ref; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_commits
    ADD CONSTRAINT uq_review_commits_review_ref UNIQUE (review_id, ref);


--
-- Name: sentry_file_signals uq_sentry_file_signals_window; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.sentry_file_signals
    ADD CONSTRAINT uq_sentry_file_signals_window UNIQUE (repository_id, file_path, function_name, window_start);


--
-- Name: user_identities user_identities_org_id_kind_value_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.user_identities
    ADD CONSTRAINT user_identities_org_id_kind_value_key UNIQUE (org_id, kind, value);


--
-- Name: user_identities user_identities_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.user_identities
    ADD CONSTRAINT user_identities_pkey PRIMARY KEY (id);


--
-- Name: user_management_audit user_management_audit_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.user_management_audit
    ADD CONSTRAINT user_management_audit_pkey PRIMARY KEY (id);


--
-- Name: user_notification_preferences user_notification_preferences_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.user_notification_preferences
    ADD CONSTRAINT user_notification_preferences_pkey PRIMARY KEY (user_id);


--
-- Name: user_role_history user_role_history_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.user_role_history
    ADD CONSTRAINT user_role_history_pkey PRIMARY KEY (id);


--
-- Name: user_roles user_roles_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.user_roles
    ADD CONSTRAINT user_roles_pkey PRIMARY KEY (user_id, role_id, org_id);


--
-- Name: users users_email_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.users
    ADD CONSTRAINT users_email_key UNIQUE (email);


--
-- Name: users users_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.users
    ADD CONSTRAINT users_pkey PRIMARY KEY (id);


--
-- Name: webhook_registry webhook_registry_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.webhook_registry
    ADD CONSTRAINT webhook_registry_pkey PRIMARY KEY (id);


--
-- Name: idx_audit_events_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_audit_events_id ON ONLY public.audit_events USING btree (id);


--
-- Name: audit_events_2026_10_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2026_10_id_idx ON public.audit_events_2026_10 USING btree (id);


--
-- Name: idx_audit_events_org_action_time; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_audit_events_org_action_time ON ONLY public.audit_events USING btree (org_id, action, occurred_at DESC);


--
-- Name: audit_events_2026_10_org_id_action_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2026_10_org_id_action_occurred_at_idx ON public.audit_events_2026_10 USING btree (org_id, action, occurred_at DESC);


--
-- Name: idx_audit_events_org_actor_time; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_audit_events_org_actor_time ON ONLY public.audit_events USING btree (org_id, actor_user_id, occurred_at DESC);


--
-- Name: audit_events_2026_10_org_id_actor_user_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2026_10_org_id_actor_user_id_occurred_at_idx ON public.audit_events_2026_10 USING btree (org_id, actor_user_id, occurred_at DESC);


--
-- Name: idx_audit_events_org_category_time; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_audit_events_org_category_time ON ONLY public.audit_events USING btree (org_id, category, occurred_at DESC);


--
-- Name: audit_events_2026_10_org_id_category_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2026_10_org_id_category_occurred_at_idx ON public.audit_events_2026_10 USING btree (org_id, category, occurred_at DESC);


--
-- Name: idx_audit_events_org_time; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_audit_events_org_time ON ONLY public.audit_events USING btree (org_id, occurred_at DESC, id DESC);


--
-- Name: audit_events_2026_10_org_id_occurred_at_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2026_10_org_id_occurred_at_id_idx ON public.audit_events_2026_10 USING btree (org_id, occurred_at DESC, id DESC);


--
-- Name: idx_audit_events_org_outcome_time; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_audit_events_org_outcome_time ON ONLY public.audit_events USING btree (org_id, outcome, occurred_at DESC);


--
-- Name: audit_events_2026_10_org_id_outcome_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2026_10_org_id_outcome_occurred_at_idx ON public.audit_events_2026_10 USING btree (org_id, outcome, occurred_at DESC);


--
-- Name: idx_audit_events_org_seq; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_audit_events_org_seq ON ONLY public.audit_events USING btree (org_id, seq) WHERE (seq IS NOT NULL);


--
-- Name: audit_events_2026_10_org_id_seq_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2026_10_org_id_seq_idx ON public.audit_events_2026_10 USING btree (org_id, seq) WHERE (seq IS NOT NULL);


--
-- Name: idx_audit_events_org_severity_time; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_audit_events_org_severity_time ON ONLY public.audit_events USING btree (org_id, severity, occurred_at DESC);


--
-- Name: audit_events_2026_10_org_id_severity_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2026_10_org_id_severity_occurred_at_idx ON public.audit_events_2026_10 USING btree (org_id, severity, occurred_at DESC);


--
-- Name: uq_audit_events_legacy; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX uq_audit_events_legacy ON ONLY public.audit_events USING btree (source, legacy_id, occurred_at) WHERE (legacy_id IS NOT NULL);


--
-- Name: audit_events_2026_10_source_legacy_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX audit_events_2026_10_source_legacy_id_occurred_at_idx ON public.audit_events_2026_10 USING btree (source, legacy_id, occurred_at) WHERE (legacy_id IS NOT NULL);


--
-- Name: audit_events_2026_11_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2026_11_id_idx ON public.audit_events_2026_11 USING btree (id);


--
-- Name: audit_events_2026_11_org_id_action_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2026_11_org_id_action_occurred_at_idx ON public.audit_events_2026_11 USING btree (org_id, action, occurred_at DESC);


--
-- Name: audit_events_2026_11_org_id_actor_user_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2026_11_org_id_actor_user_id_occurred_at_idx ON public.audit_events_2026_11 USING btree (org_id, actor_user_id, occurred_at DESC);


--
-- Name: audit_events_2026_11_org_id_category_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2026_11_org_id_category_occurred_at_idx ON public.audit_events_2026_11 USING btree (org_id, category, occurred_at DESC);


--
-- Name: audit_events_2026_11_org_id_occurred_at_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2026_11_org_id_occurred_at_id_idx ON public.audit_events_2026_11 USING btree (org_id, occurred_at DESC, id DESC);


--
-- Name: audit_events_2026_11_org_id_outcome_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2026_11_org_id_outcome_occurred_at_idx ON public.audit_events_2026_11 USING btree (org_id, outcome, occurred_at DESC);


--
-- Name: audit_events_2026_11_org_id_seq_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2026_11_org_id_seq_idx ON public.audit_events_2026_11 USING btree (org_id, seq) WHERE (seq IS NOT NULL);


--
-- Name: audit_events_2026_11_org_id_severity_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2026_11_org_id_severity_occurred_at_idx ON public.audit_events_2026_11 USING btree (org_id, severity, occurred_at DESC);


--
-- Name: audit_events_2026_11_source_legacy_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX audit_events_2026_11_source_legacy_id_occurred_at_idx ON public.audit_events_2026_11 USING btree (source, legacy_id, occurred_at) WHERE (legacy_id IS NOT NULL);


--
-- Name: audit_events_2026_12_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2026_12_id_idx ON public.audit_events_2026_12 USING btree (id);


--
-- Name: audit_events_2026_12_org_id_action_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2026_12_org_id_action_occurred_at_idx ON public.audit_events_2026_12 USING btree (org_id, action, occurred_at DESC);


--
-- Name: audit_events_2026_12_org_id_actor_user_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2026_12_org_id_actor_user_id_occurred_at_idx ON public.audit_events_2026_12 USING btree (org_id, actor_user_id, occurred_at DESC);


--
-- Name: audit_events_2026_12_org_id_category_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2026_12_org_id_category_occurred_at_idx ON public.audit_events_2026_12 USING btree (org_id, category, occurred_at DESC);


--
-- Name: audit_events_2026_12_org_id_occurred_at_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2026_12_org_id_occurred_at_id_idx ON public.audit_events_2026_12 USING btree (org_id, occurred_at DESC, id DESC);


--
-- Name: audit_events_2026_12_org_id_outcome_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2026_12_org_id_outcome_occurred_at_idx ON public.audit_events_2026_12 USING btree (org_id, outcome, occurred_at DESC);


--
-- Name: audit_events_2026_12_org_id_seq_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2026_12_org_id_seq_idx ON public.audit_events_2026_12 USING btree (org_id, seq) WHERE (seq IS NOT NULL);


--
-- Name: audit_events_2026_12_org_id_severity_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2026_12_org_id_severity_occurred_at_idx ON public.audit_events_2026_12 USING btree (org_id, severity, occurred_at DESC);


--
-- Name: audit_events_2026_12_source_legacy_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX audit_events_2026_12_source_legacy_id_occurred_at_idx ON public.audit_events_2026_12 USING btree (source, legacy_id, occurred_at) WHERE (legacy_id IS NOT NULL);


--
-- Name: audit_events_2027_01_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_01_id_idx ON public.audit_events_2027_01 USING btree (id);


--
-- Name: audit_events_2027_01_org_id_action_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_01_org_id_action_occurred_at_idx ON public.audit_events_2027_01 USING btree (org_id, action, occurred_at DESC);


--
-- Name: audit_events_2027_01_org_id_actor_user_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_01_org_id_actor_user_id_occurred_at_idx ON public.audit_events_2027_01 USING btree (org_id, actor_user_id, occurred_at DESC);


--
-- Name: audit_events_2027_01_org_id_category_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_01_org_id_category_occurred_at_idx ON public.audit_events_2027_01 USING btree (org_id, category, occurred_at DESC);


--
-- Name: audit_events_2027_01_org_id_occurred_at_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_01_org_id_occurred_at_id_idx ON public.audit_events_2027_01 USING btree (org_id, occurred_at DESC, id DESC);


--
-- Name: audit_events_2027_01_org_id_outcome_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_01_org_id_outcome_occurred_at_idx ON public.audit_events_2027_01 USING btree (org_id, outcome, occurred_at DESC);


--
-- Name: audit_events_2027_01_org_id_seq_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_01_org_id_seq_idx ON public.audit_events_2027_01 USING btree (org_id, seq) WHERE (seq IS NOT NULL);


--
-- Name: audit_events_2027_01_org_id_severity_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_01_org_id_severity_occurred_at_idx ON public.audit_events_2027_01 USING btree (org_id, severity, occurred_at DESC);


--
-- Name: audit_events_2027_01_source_legacy_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX audit_events_2027_01_source_legacy_id_occurred_at_idx ON public.audit_events_2027_01 USING btree (source, legacy_id, occurred_at) WHERE (legacy_id IS NOT NULL);


--
-- Name: audit_events_2027_02_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_02_id_idx ON public.audit_events_2027_02 USING btree (id);


--
-- Name: audit_events_2027_02_org_id_action_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_02_org_id_action_occurred_at_idx ON public.audit_events_2027_02 USING btree (org_id, action, occurred_at DESC);


--
-- Name: audit_events_2027_02_org_id_actor_user_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_02_org_id_actor_user_id_occurred_at_idx ON public.audit_events_2027_02 USING btree (org_id, actor_user_id, occurred_at DESC);


--
-- Name: audit_events_2027_02_org_id_category_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_02_org_id_category_occurred_at_idx ON public.audit_events_2027_02 USING btree (org_id, category, occurred_at DESC);


--
-- Name: audit_events_2027_02_org_id_occurred_at_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_02_org_id_occurred_at_id_idx ON public.audit_events_2027_02 USING btree (org_id, occurred_at DESC, id DESC);


--
-- Name: audit_events_2027_02_org_id_outcome_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_02_org_id_outcome_occurred_at_idx ON public.audit_events_2027_02 USING btree (org_id, outcome, occurred_at DESC);


--
-- Name: audit_events_2027_02_org_id_seq_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_02_org_id_seq_idx ON public.audit_events_2027_02 USING btree (org_id, seq) WHERE (seq IS NOT NULL);


--
-- Name: audit_events_2027_02_org_id_severity_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_02_org_id_severity_occurred_at_idx ON public.audit_events_2027_02 USING btree (org_id, severity, occurred_at DESC);


--
-- Name: audit_events_2027_02_source_legacy_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX audit_events_2027_02_source_legacy_id_occurred_at_idx ON public.audit_events_2027_02 USING btree (source, legacy_id, occurred_at) WHERE (legacy_id IS NOT NULL);


--
-- Name: audit_events_2027_03_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_03_id_idx ON public.audit_events_2027_03 USING btree (id);


--
-- Name: audit_events_2027_03_org_id_action_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_03_org_id_action_occurred_at_idx ON public.audit_events_2027_03 USING btree (org_id, action, occurred_at DESC);


--
-- Name: audit_events_2027_03_org_id_actor_user_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_03_org_id_actor_user_id_occurred_at_idx ON public.audit_events_2027_03 USING btree (org_id, actor_user_id, occurred_at DESC);


--
-- Name: audit_events_2027_03_org_id_category_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_03_org_id_category_occurred_at_idx ON public.audit_events_2027_03 USING btree (org_id, category, occurred_at DESC);


--
-- Name: audit_events_2027_03_org_id_occurred_at_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_03_org_id_occurred_at_id_idx ON public.audit_events_2027_03 USING btree (org_id, occurred_at DESC, id DESC);


--
-- Name: audit_events_2027_03_org_id_outcome_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_03_org_id_outcome_occurred_at_idx ON public.audit_events_2027_03 USING btree (org_id, outcome, occurred_at DESC);


--
-- Name: audit_events_2027_03_org_id_seq_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_03_org_id_seq_idx ON public.audit_events_2027_03 USING btree (org_id, seq) WHERE (seq IS NOT NULL);


--
-- Name: audit_events_2027_03_org_id_severity_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_03_org_id_severity_occurred_at_idx ON public.audit_events_2027_03 USING btree (org_id, severity, occurred_at DESC);


--
-- Name: audit_events_2027_03_source_legacy_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX audit_events_2027_03_source_legacy_id_occurred_at_idx ON public.audit_events_2027_03 USING btree (source, legacy_id, occurred_at) WHERE (legacy_id IS NOT NULL);


--
-- Name: audit_events_2027_04_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_04_id_idx ON public.audit_events_2027_04 USING btree (id);


--
-- Name: audit_events_2027_04_org_id_action_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_04_org_id_action_occurred_at_idx ON public.audit_events_2027_04 USING btree (org_id, action, occurred_at DESC);


--
-- Name: audit_events_2027_04_org_id_actor_user_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_04_org_id_actor_user_id_occurred_at_idx ON public.audit_events_2027_04 USING btree (org_id, actor_user_id, occurred_at DESC);


--
-- Name: audit_events_2027_04_org_id_category_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_04_org_id_category_occurred_at_idx ON public.audit_events_2027_04 USING btree (org_id, category, occurred_at DESC);


--
-- Name: audit_events_2027_04_org_id_occurred_at_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_04_org_id_occurred_at_id_idx ON public.audit_events_2027_04 USING btree (org_id, occurred_at DESC, id DESC);


--
-- Name: audit_events_2027_04_org_id_outcome_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_04_org_id_outcome_occurred_at_idx ON public.audit_events_2027_04 USING btree (org_id, outcome, occurred_at DESC);


--
-- Name: audit_events_2027_04_org_id_seq_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_04_org_id_seq_idx ON public.audit_events_2027_04 USING btree (org_id, seq) WHERE (seq IS NOT NULL);


--
-- Name: audit_events_2027_04_org_id_severity_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_04_org_id_severity_occurred_at_idx ON public.audit_events_2027_04 USING btree (org_id, severity, occurred_at DESC);


--
-- Name: audit_events_2027_04_source_legacy_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX audit_events_2027_04_source_legacy_id_occurred_at_idx ON public.audit_events_2027_04 USING btree (source, legacy_id, occurred_at) WHERE (legacy_id IS NOT NULL);


--
-- Name: audit_events_2027_05_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_05_id_idx ON public.audit_events_2027_05 USING btree (id);


--
-- Name: audit_events_2027_05_org_id_action_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_05_org_id_action_occurred_at_idx ON public.audit_events_2027_05 USING btree (org_id, action, occurred_at DESC);


--
-- Name: audit_events_2027_05_org_id_actor_user_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_05_org_id_actor_user_id_occurred_at_idx ON public.audit_events_2027_05 USING btree (org_id, actor_user_id, occurred_at DESC);


--
-- Name: audit_events_2027_05_org_id_category_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_05_org_id_category_occurred_at_idx ON public.audit_events_2027_05 USING btree (org_id, category, occurred_at DESC);


--
-- Name: audit_events_2027_05_org_id_occurred_at_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_05_org_id_occurred_at_id_idx ON public.audit_events_2027_05 USING btree (org_id, occurred_at DESC, id DESC);


--
-- Name: audit_events_2027_05_org_id_outcome_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_05_org_id_outcome_occurred_at_idx ON public.audit_events_2027_05 USING btree (org_id, outcome, occurred_at DESC);


--
-- Name: audit_events_2027_05_org_id_seq_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_05_org_id_seq_idx ON public.audit_events_2027_05 USING btree (org_id, seq) WHERE (seq IS NOT NULL);


--
-- Name: audit_events_2027_05_org_id_severity_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_05_org_id_severity_occurred_at_idx ON public.audit_events_2027_05 USING btree (org_id, severity, occurred_at DESC);


--
-- Name: audit_events_2027_05_source_legacy_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX audit_events_2027_05_source_legacy_id_occurred_at_idx ON public.audit_events_2027_05 USING btree (source, legacy_id, occurred_at) WHERE (legacy_id IS NOT NULL);


--
-- Name: audit_events_2027_06_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_06_id_idx ON public.audit_events_2027_06 USING btree (id);


--
-- Name: audit_events_2027_06_org_id_action_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_06_org_id_action_occurred_at_idx ON public.audit_events_2027_06 USING btree (org_id, action, occurred_at DESC);


--
-- Name: audit_events_2027_06_org_id_actor_user_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_06_org_id_actor_user_id_occurred_at_idx ON public.audit_events_2027_06 USING btree (org_id, actor_user_id, occurred_at DESC);


--
-- Name: audit_events_2027_06_org_id_category_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_06_org_id_category_occurred_at_idx ON public.audit_events_2027_06 USING btree (org_id, category, occurred_at DESC);


--
-- Name: audit_events_2027_06_org_id_occurred_at_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_06_org_id_occurred_at_id_idx ON public.audit_events_2027_06 USING btree (org_id, occurred_at DESC, id DESC);


--
-- Name: audit_events_2027_06_org_id_outcome_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_06_org_id_outcome_occurred_at_idx ON public.audit_events_2027_06 USING btree (org_id, outcome, occurred_at DESC);


--
-- Name: audit_events_2027_06_org_id_seq_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_06_org_id_seq_idx ON public.audit_events_2027_06 USING btree (org_id, seq) WHERE (seq IS NOT NULL);


--
-- Name: audit_events_2027_06_org_id_severity_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_06_org_id_severity_occurred_at_idx ON public.audit_events_2027_06 USING btree (org_id, severity, occurred_at DESC);


--
-- Name: audit_events_2027_06_source_legacy_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX audit_events_2027_06_source_legacy_id_occurred_at_idx ON public.audit_events_2027_06 USING btree (source, legacy_id, occurred_at) WHERE (legacy_id IS NOT NULL);


--
-- Name: audit_events_2027_07_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_07_id_idx ON public.audit_events_2027_07 USING btree (id);


--
-- Name: audit_events_2027_07_org_id_action_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_07_org_id_action_occurred_at_idx ON public.audit_events_2027_07 USING btree (org_id, action, occurred_at DESC);


--
-- Name: audit_events_2027_07_org_id_actor_user_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_07_org_id_actor_user_id_occurred_at_idx ON public.audit_events_2027_07 USING btree (org_id, actor_user_id, occurred_at DESC);


--
-- Name: audit_events_2027_07_org_id_category_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_07_org_id_category_occurred_at_idx ON public.audit_events_2027_07 USING btree (org_id, category, occurred_at DESC);


--
-- Name: audit_events_2027_07_org_id_occurred_at_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_07_org_id_occurred_at_id_idx ON public.audit_events_2027_07 USING btree (org_id, occurred_at DESC, id DESC);


--
-- Name: audit_events_2027_07_org_id_outcome_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_07_org_id_outcome_occurred_at_idx ON public.audit_events_2027_07 USING btree (org_id, outcome, occurred_at DESC);


--
-- Name: audit_events_2027_07_org_id_seq_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_07_org_id_seq_idx ON public.audit_events_2027_07 USING btree (org_id, seq) WHERE (seq IS NOT NULL);


--
-- Name: audit_events_2027_07_org_id_severity_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_07_org_id_severity_occurred_at_idx ON public.audit_events_2027_07 USING btree (org_id, severity, occurred_at DESC);


--
-- Name: audit_events_2027_07_source_legacy_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX audit_events_2027_07_source_legacy_id_occurred_at_idx ON public.audit_events_2027_07 USING btree (source, legacy_id, occurred_at) WHERE (legacy_id IS NOT NULL);


--
-- Name: audit_events_2027_08_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_08_id_idx ON public.audit_events_2027_08 USING btree (id);


--
-- Name: audit_events_2027_08_org_id_action_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_08_org_id_action_occurred_at_idx ON public.audit_events_2027_08 USING btree (org_id, action, occurred_at DESC);


--
-- Name: audit_events_2027_08_org_id_actor_user_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_08_org_id_actor_user_id_occurred_at_idx ON public.audit_events_2027_08 USING btree (org_id, actor_user_id, occurred_at DESC);


--
-- Name: audit_events_2027_08_org_id_category_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_08_org_id_category_occurred_at_idx ON public.audit_events_2027_08 USING btree (org_id, category, occurred_at DESC);


--
-- Name: audit_events_2027_08_org_id_occurred_at_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_08_org_id_occurred_at_id_idx ON public.audit_events_2027_08 USING btree (org_id, occurred_at DESC, id DESC);


--
-- Name: audit_events_2027_08_org_id_outcome_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_08_org_id_outcome_occurred_at_idx ON public.audit_events_2027_08 USING btree (org_id, outcome, occurred_at DESC);


--
-- Name: audit_events_2027_08_org_id_seq_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_08_org_id_seq_idx ON public.audit_events_2027_08 USING btree (org_id, seq) WHERE (seq IS NOT NULL);


--
-- Name: audit_events_2027_08_org_id_severity_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_08_org_id_severity_occurred_at_idx ON public.audit_events_2027_08 USING btree (org_id, severity, occurred_at DESC);


--
-- Name: audit_events_2027_08_source_legacy_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX audit_events_2027_08_source_legacy_id_occurred_at_idx ON public.audit_events_2027_08 USING btree (source, legacy_id, occurred_at) WHERE (legacy_id IS NOT NULL);


--
-- Name: audit_events_2027_09_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_09_id_idx ON public.audit_events_2027_09 USING btree (id);


--
-- Name: audit_events_2027_09_org_id_action_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_09_org_id_action_occurred_at_idx ON public.audit_events_2027_09 USING btree (org_id, action, occurred_at DESC);


--
-- Name: audit_events_2027_09_org_id_actor_user_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_09_org_id_actor_user_id_occurred_at_idx ON public.audit_events_2027_09 USING btree (org_id, actor_user_id, occurred_at DESC);


--
-- Name: audit_events_2027_09_org_id_category_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_09_org_id_category_occurred_at_idx ON public.audit_events_2027_09 USING btree (org_id, category, occurred_at DESC);


--
-- Name: audit_events_2027_09_org_id_occurred_at_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_09_org_id_occurred_at_id_idx ON public.audit_events_2027_09 USING btree (org_id, occurred_at DESC, id DESC);


--
-- Name: audit_events_2027_09_org_id_outcome_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_09_org_id_outcome_occurred_at_idx ON public.audit_events_2027_09 USING btree (org_id, outcome, occurred_at DESC);


--
-- Name: audit_events_2027_09_org_id_seq_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_09_org_id_seq_idx ON public.audit_events_2027_09 USING btree (org_id, seq) WHERE (seq IS NOT NULL);


--
-- Name: audit_events_2027_09_org_id_severity_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_09_org_id_severity_occurred_at_idx ON public.audit_events_2027_09 USING btree (org_id, severity, occurred_at DESC);


--
-- Name: audit_events_2027_09_source_legacy_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX audit_events_2027_09_source_legacy_id_occurred_at_idx ON public.audit_events_2027_09 USING btree (source, legacy_id, occurred_at) WHERE (legacy_id IS NOT NULL);


--
-- Name: audit_events_2027_10_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_10_id_idx ON public.audit_events_2027_10 USING btree (id);


--
-- Name: audit_events_2027_10_org_id_action_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_10_org_id_action_occurred_at_idx ON public.audit_events_2027_10 USING btree (org_id, action, occurred_at DESC);


--
-- Name: audit_events_2027_10_org_id_actor_user_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_10_org_id_actor_user_id_occurred_at_idx ON public.audit_events_2027_10 USING btree (org_id, actor_user_id, occurred_at DESC);


--
-- Name: audit_events_2027_10_org_id_category_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_10_org_id_category_occurred_at_idx ON public.audit_events_2027_10 USING btree (org_id, category, occurred_at DESC);


--
-- Name: audit_events_2027_10_org_id_occurred_at_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_10_org_id_occurred_at_id_idx ON public.audit_events_2027_10 USING btree (org_id, occurred_at DESC, id DESC);


--
-- Name: audit_events_2027_10_org_id_outcome_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_10_org_id_outcome_occurred_at_idx ON public.audit_events_2027_10 USING btree (org_id, outcome, occurred_at DESC);


--
-- Name: audit_events_2027_10_org_id_seq_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_10_org_id_seq_idx ON public.audit_events_2027_10 USING btree (org_id, seq) WHERE (seq IS NOT NULL);


--
-- Name: audit_events_2027_10_org_id_severity_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_10_org_id_severity_occurred_at_idx ON public.audit_events_2027_10 USING btree (org_id, severity, occurred_at DESC);


--
-- Name: audit_events_2027_10_source_legacy_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX audit_events_2027_10_source_legacy_id_occurred_at_idx ON public.audit_events_2027_10 USING btree (source, legacy_id, occurred_at) WHERE (legacy_id IS NOT NULL);


--
-- Name: audit_events_2027_11_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_11_id_idx ON public.audit_events_2027_11 USING btree (id);


--
-- Name: audit_events_2027_11_org_id_action_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_11_org_id_action_occurred_at_idx ON public.audit_events_2027_11 USING btree (org_id, action, occurred_at DESC);


--
-- Name: audit_events_2027_11_org_id_actor_user_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_11_org_id_actor_user_id_occurred_at_idx ON public.audit_events_2027_11 USING btree (org_id, actor_user_id, occurred_at DESC);


--
-- Name: audit_events_2027_11_org_id_category_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_11_org_id_category_occurred_at_idx ON public.audit_events_2027_11 USING btree (org_id, category, occurred_at DESC);


--
-- Name: audit_events_2027_11_org_id_occurred_at_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_11_org_id_occurred_at_id_idx ON public.audit_events_2027_11 USING btree (org_id, occurred_at DESC, id DESC);


--
-- Name: audit_events_2027_11_org_id_outcome_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_11_org_id_outcome_occurred_at_idx ON public.audit_events_2027_11 USING btree (org_id, outcome, occurred_at DESC);


--
-- Name: audit_events_2027_11_org_id_seq_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_11_org_id_seq_idx ON public.audit_events_2027_11 USING btree (org_id, seq) WHERE (seq IS NOT NULL);


--
-- Name: audit_events_2027_11_org_id_severity_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_11_org_id_severity_occurred_at_idx ON public.audit_events_2027_11 USING btree (org_id, severity, occurred_at DESC);


--
-- Name: audit_events_2027_11_source_legacy_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX audit_events_2027_11_source_legacy_id_occurred_at_idx ON public.audit_events_2027_11 USING btree (source, legacy_id, occurred_at) WHERE (legacy_id IS NOT NULL);


--
-- Name: audit_events_2027_12_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_12_id_idx ON public.audit_events_2027_12 USING btree (id);


--
-- Name: audit_events_2027_12_org_id_action_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_12_org_id_action_occurred_at_idx ON public.audit_events_2027_12 USING btree (org_id, action, occurred_at DESC);


--
-- Name: audit_events_2027_12_org_id_actor_user_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_12_org_id_actor_user_id_occurred_at_idx ON public.audit_events_2027_12 USING btree (org_id, actor_user_id, occurred_at DESC);


--
-- Name: audit_events_2027_12_org_id_category_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_12_org_id_category_occurred_at_idx ON public.audit_events_2027_12 USING btree (org_id, category, occurred_at DESC);


--
-- Name: audit_events_2027_12_org_id_occurred_at_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_12_org_id_occurred_at_id_idx ON public.audit_events_2027_12 USING btree (org_id, occurred_at DESC, id DESC);


--
-- Name: audit_events_2027_12_org_id_outcome_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_12_org_id_outcome_occurred_at_idx ON public.audit_events_2027_12 USING btree (org_id, outcome, occurred_at DESC);


--
-- Name: audit_events_2027_12_org_id_seq_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_12_org_id_seq_idx ON public.audit_events_2027_12 USING btree (org_id, seq) WHERE (seq IS NOT NULL);


--
-- Name: audit_events_2027_12_org_id_severity_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2027_12_org_id_severity_occurred_at_idx ON public.audit_events_2027_12 USING btree (org_id, severity, occurred_at DESC);


--
-- Name: audit_events_2027_12_source_legacy_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX audit_events_2027_12_source_legacy_id_occurred_at_idx ON public.audit_events_2027_12 USING btree (source, legacy_id, occurred_at) WHERE (legacy_id IS NOT NULL);


--
-- Name: audit_events_2028_01_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2028_01_id_idx ON public.audit_events_2028_01 USING btree (id);


--
-- Name: audit_events_2028_01_org_id_action_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2028_01_org_id_action_occurred_at_idx ON public.audit_events_2028_01 USING btree (org_id, action, occurred_at DESC);


--
-- Name: audit_events_2028_01_org_id_actor_user_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2028_01_org_id_actor_user_id_occurred_at_idx ON public.audit_events_2028_01 USING btree (org_id, actor_user_id, occurred_at DESC);


--
-- Name: audit_events_2028_01_org_id_category_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2028_01_org_id_category_occurred_at_idx ON public.audit_events_2028_01 USING btree (org_id, category, occurred_at DESC);


--
-- Name: audit_events_2028_01_org_id_occurred_at_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2028_01_org_id_occurred_at_id_idx ON public.audit_events_2028_01 USING btree (org_id, occurred_at DESC, id DESC);


--
-- Name: audit_events_2028_01_org_id_outcome_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2028_01_org_id_outcome_occurred_at_idx ON public.audit_events_2028_01 USING btree (org_id, outcome, occurred_at DESC);


--
-- Name: audit_events_2028_01_org_id_seq_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2028_01_org_id_seq_idx ON public.audit_events_2028_01 USING btree (org_id, seq) WHERE (seq IS NOT NULL);


--
-- Name: audit_events_2028_01_org_id_severity_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_2028_01_org_id_severity_occurred_at_idx ON public.audit_events_2028_01 USING btree (org_id, severity, occurred_at DESC);


--
-- Name: audit_events_2028_01_source_legacy_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX audit_events_2028_01_source_legacy_id_occurred_at_idx ON public.audit_events_2028_01 USING btree (source, legacy_id, occurred_at) WHERE (legacy_id IS NOT NULL);


--
-- Name: audit_events_default_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_default_id_idx ON public.audit_events_default USING btree (id);


--
-- Name: audit_events_default_org_id_action_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_default_org_id_action_occurred_at_idx ON public.audit_events_default USING btree (org_id, action, occurred_at DESC);


--
-- Name: audit_events_default_org_id_actor_user_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_default_org_id_actor_user_id_occurred_at_idx ON public.audit_events_default USING btree (org_id, actor_user_id, occurred_at DESC);


--
-- Name: audit_events_default_org_id_category_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_default_org_id_category_occurred_at_idx ON public.audit_events_default USING btree (org_id, category, occurred_at DESC);


--
-- Name: audit_events_default_org_id_occurred_at_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_default_org_id_occurred_at_id_idx ON public.audit_events_default USING btree (org_id, occurred_at DESC, id DESC);


--
-- Name: audit_events_default_org_id_outcome_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_default_org_id_outcome_occurred_at_idx ON public.audit_events_default USING btree (org_id, outcome, occurred_at DESC);


--
-- Name: audit_events_default_org_id_seq_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_default_org_id_seq_idx ON public.audit_events_default USING btree (org_id, seq) WHERE (seq IS NOT NULL);


--
-- Name: audit_events_default_org_id_severity_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX audit_events_default_org_id_severity_occurred_at_idx ON public.audit_events_default USING btree (org_id, severity, occurred_at DESC);


--
-- Name: audit_events_default_source_legacy_id_occurred_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX audit_events_default_source_legacy_id_occurred_at_idx ON public.audit_events_default USING btree (source, legacy_id, occurred_at) WHERE (legacy_id IS NOT NULL);


--
-- Name: idx_ai_comments_created_at; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_ai_comments_created_at ON public.ai_comments USING btree (created_at DESC);


--
-- Name: idx_ai_comments_file_path; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_ai_comments_file_path ON public.ai_comments USING btree (file_path) WHERE (file_path IS NOT NULL);


--
-- Name: idx_ai_comments_org_created; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_ai_comments_org_created ON public.ai_comments USING btree (org_id, created_at DESC);


--
-- Name: idx_ai_comments_org_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_ai_comments_org_id ON public.ai_comments USING btree (org_id);


--
-- Name: idx_ai_comments_org_review; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_ai_comments_org_review ON public.ai_comments USING btree (org_id, review_id);


--
-- Name: idx_ai_comments_review_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_ai_comments_review_id ON public.ai_comments USING btree (review_id);


--
-- Name: idx_ai_comments_type; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_ai_comments_type ON public.ai_comments USING btree (comment_type);


--
-- Name: idx_ai_connectors_org_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_ai_connectors_org_id ON public.ai_connectors USING btree (org_id);


--
-- Name: idx_ai_connectors_org_provider; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_ai_connectors_org_provider ON public.ai_connectors USING btree (org_id, provider_name);


--
-- Name: idx_ai_connectors_org_role_order; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_ai_connectors_org_role_order ON public.ai_connectors USING btree (org_id, role, display_order);


--
-- Name: idx_ai_connectors_provider_name; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_ai_connectors_provider_name ON public.ai_connectors USING btree (provider_name);


--
-- Name: idx_ai_models_provider; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_ai_models_provider ON public.ai_models USING btree (provider);


--
-- Name: idx_api_keys_key_hash; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_api_keys_key_hash ON public.api_keys USING btree (key_hash);


--
-- Name: idx_api_keys_key_prefix; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_api_keys_key_prefix ON public.api_keys USING btree (key_prefix);


--
-- Name: idx_api_keys_org_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_api_keys_org_id ON public.api_keys USING btree (org_id);


--
-- Name: idx_api_keys_org_kind; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_api_keys_org_kind ON public.api_keys USING btree (org_id, kind) WHERE (revoked_at IS NULL);


--
-- Name: idx_api_keys_user_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_api_keys_user_id ON public.api_keys USING btree (user_id);


--
-- Name: idx_appsumo_deliveries_license; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_appsumo_deliveries_license ON public.appsumo_deliveries USING btree (license_key, received_at);


--
-- Name: idx_appsumo_deliveries_received; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_appsumo_deliveries_received ON public.appsumo_deliveries USING btree (received_at);


--
-- Name: idx_appsumo_webhook_events_license; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_appsumo_webhook_events_license ON public.appsumo_webhook_events USING btree (license_key, created_at_ms);


--
-- Name: idx_audit_org_action; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_audit_org_action ON public.user_management_audit USING btree (org_id, action, created_at DESC);


--
-- Name: idx_audit_performed_by; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_audit_performed_by ON public.user_management_audit USING btree (performed_by_user_id, created_at DESC);


--
-- Name: idx_audit_target_time; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_audit_target_time ON public.user_management_audit USING btree (target_user_id, created_at DESC);


--
-- Name: idx_auth_tokens_active_sessions; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_auth_tokens_active_sessions ON public.auth_tokens USING btree (user_id, last_used_at) WHERE (((token_type)::text = 'session'::text) AND (is_active = true));


--
-- Name: idx_auth_tokens_cleanup; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_auth_tokens_cleanup ON public.auth_tokens USING btree (token_type, expires_at, is_active);


--
-- Name: idx_auth_tokens_expires; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_auth_tokens_expires ON public.auth_tokens USING btree (expires_at) WHERE (is_active = true);


--
-- Name: idx_auth_tokens_hash; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_auth_tokens_hash ON public.auth_tokens USING btree (token_hash) WHERE (is_active = true);


--
-- Name: idx_auth_tokens_last_used; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_auth_tokens_last_used ON public.auth_tokens USING btree (last_used_at) WHERE (is_active = true);


--
-- Name: idx_auth_tokens_refresh; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_auth_tokens_refresh ON public.auth_tokens USING btree (token_hash, token_type) WHERE (((token_type)::text = 'refresh'::text) AND (is_active = true));


--
-- Name: idx_auth_tokens_type_user; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_auth_tokens_type_user ON public.auth_tokens USING btree (token_type, user_id) WHERE (is_active = true);


--
-- Name: idx_auth_tokens_user_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_auth_tokens_user_id ON public.auth_tokens USING btree (user_id);


--
-- Name: idx_auto_approve_policies_org; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_auto_approve_policies_org ON public.auto_approve_policies USING btree (org_id);


--
-- Name: idx_auto_approve_policies_org_default; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX idx_auto_approve_policies_org_default ON public.auto_approve_policies USING btree (org_id) WHERE (repository_id IS NULL);


--
-- Name: idx_auto_approve_policies_org_repo; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX idx_auto_approve_policies_org_repo ON public.auto_approve_policies USING btree (org_id, repository_id) WHERE (repository_id IS NOT NULL);


--
-- Name: idx_billing_notification_outbox_org_created; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_billing_notification_outbox_org_created ON public.billing_notification_outbox USING btree (org_id, created_at DESC);


--
-- Name: idx_billing_notification_outbox_pending; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_billing_notification_outbox_pending ON public.billing_notification_outbox USING btree (status, send_after, created_at) WHERE ((status)::text = ANY (ARRAY[('pending'::character varying)::text, ('failed'::character varying)::text]));


--
-- Name: idx_blast_radius_hunks_org_combined; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_blast_radius_hunks_org_combined ON public.blast_radius_hunks USING btree (org_id, combined DESC);


--
-- Name: idx_blast_radius_hunks_review_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_blast_radius_hunks_review_id ON public.blast_radius_hunks USING btree (review_id);


--
-- Name: idx_chat_charts_message; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_chat_charts_message ON public.chat_charts USING btree (message_id);


--
-- Name: idx_chat_conversations_search; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_chat_conversations_search ON public.chat_conversations USING gin (search_vector);


--
-- Name: idx_chat_conversations_title_trgm; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_chat_conversations_title_trgm ON public.chat_conversations USING gin (title public.gin_trgm_ops);


--
-- Name: idx_chat_conversations_user_active; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_chat_conversations_user_active ON public.chat_conversations USING btree (user_id, org_id, updated_at DESC) WHERE (deleted_at IS NULL);


--
-- Name: idx_chat_conversations_user_active_surface; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_chat_conversations_user_active_surface ON public.chat_conversations USING btree (user_id, org_id, surface, updated_at DESC) WHERE (deleted_at IS NULL);


--
-- Name: idx_chat_files_message; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_chat_files_message ON public.chat_files USING btree (message_id);


--
-- Name: idx_chat_messages_conversation; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_chat_messages_conversation ON public.chat_messages USING btree (conversation_id, turn_seq);


--
-- Name: idx_chat_messages_search; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_chat_messages_search ON public.chat_messages USING gin (search_vector);


--
-- Name: idx_chunks_appctx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_chunks_appctx ON public.prompt_chunks USING btree (application_context_id);


--
-- Name: idx_chunks_prompt_var; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_chunks_prompt_var ON public.prompt_chunks USING btree (prompt_key, variable_name);


--
-- Name: idx_ci_rulesets_org_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_ci_rulesets_org_id ON public.ci_rulesets USING btree (org_id);


--
-- Name: idx_dashboard_cache_org_updated; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_dashboard_cache_org_updated ON public.dashboard_cache USING btree (org_id, updated_at DESC);


--
-- Name: idx_datadog_service_links_org_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_datadog_service_links_org_id ON public.datadog_service_links USING btree (org_id);


--
-- Name: idx_datadog_service_links_repo_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_datadog_service_links_repo_id ON public.datadog_service_links USING btree (repository_id);


--
-- Name: idx_datadog_signals_correlation; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_datadog_signals_correlation ON public.datadog_signals USING btree (repository_id, correlation_level);


--
-- Name: idx_datadog_signals_org_window; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_datadog_signals_org_window ON public.datadog_signals USING btree (org_id, window_start);


--
-- Name: idx_datadog_signals_repo_file; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_datadog_signals_repo_file ON public.datadog_signals USING btree (repository_id, file_path);


--
-- Name: idx_datadog_signals_service; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_datadog_signals_service ON public.datadog_signals USING btree (service_name, signal_type);


--
-- Name: idx_integration_tokens_org_created; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_integration_tokens_org_created ON public.integration_tokens USING btree (org_id, created_at);


--
-- Name: idx_integration_tokens_org_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_integration_tokens_org_id ON public.integration_tokens USING btree (org_id);


--
-- Name: idx_integration_tokens_org_provider; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_integration_tokens_org_provider ON public.integration_tokens USING btree (org_id, provider);


--
-- Name: idx_learning_events_learning; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_learning_events_learning ON public.learning_events USING btree (learning_id, created_at DESC);


--
-- Name: idx_learning_events_org_created; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_learning_events_org_created ON public.learning_events USING btree (org_id, created_at DESC);


--
-- Name: idx_learnings_active; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_learnings_active ON public.learnings USING btree (org_id) WHERE (status = 'active'::public.learning_status);


--
-- Name: idx_learnings_org_simhash; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_learnings_org_simhash ON public.learnings USING btree (org_id, simhash);


--
-- Name: idx_learnings_tags; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_learnings_tags ON public.learnings USING gin (tags);


--
-- Name: idx_learnings_tsv; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_learnings_tsv ON public.learnings USING gin (tsv);


--
-- Name: idx_license_log_action; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_license_log_action ON public.license_log USING btree (event_type);


--
-- Name: idx_license_log_processed; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_license_log_processed ON public.license_log USING btree (processed) WHERE (processed = false);


--
-- Name: idx_license_log_razorpay; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_license_log_razorpay ON public.license_log USING btree (razorpay_event_id) WHERE (razorpay_event_id IS NOT NULL);


--
-- Name: idx_license_log_subscription; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_license_log_subscription ON public.license_log USING btree (subscription_id);


--
-- Name: idx_license_log_user; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_license_log_user ON public.license_log USING btree (user_id);


--
-- Name: idx_license_seat_assignments_active; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_license_seat_assignments_active ON public.license_seat_assignments USING btree (is_active) WHERE (is_active = true);


--
-- Name: idx_license_seat_assignments_assigned_by; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_license_seat_assignments_assigned_by ON public.license_seat_assignments USING btree (assigned_by_user_id);


--
-- Name: idx_license_seat_assignments_user_active; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX idx_license_seat_assignments_user_active ON public.license_seat_assignments USING btree (user_id) WHERE (is_active = true);


--
-- Name: idx_license_state_expires_at; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_license_state_expires_at ON public.license_state USING btree (expires_at);


--
-- Name: idx_license_state_status; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_license_state_status ON public.license_state USING btree (status);


--
-- Name: idx_loc_lifecycle_log_email_pending; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_loc_lifecycle_log_email_pending ON public.loc_lifecycle_log USING btree (notified_email, created_at) WHERE (notified_email = false);


--
-- Name: idx_loc_lifecycle_log_event_type; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_loc_lifecycle_log_event_type ON public.loc_lifecycle_log USING btree (event_type);


--
-- Name: idx_loc_lifecycle_log_org_created; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_loc_lifecycle_log_org_created ON public.loc_lifecycle_log USING btree (org_id, created_at DESC);


--
-- Name: idx_loc_usage_ledger_operation; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_loc_usage_ledger_operation ON public.loc_usage_ledger USING btree (operation_type, trigger_source);


--
-- Name: idx_loc_usage_ledger_org_accounted_tokens; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_loc_usage_ledger_org_accounted_tokens ON public.loc_usage_ledger USING btree (org_id, accounted_at DESC) WHERE ((input_tokens IS NOT NULL) OR (output_tokens IS NOT NULL) OR (llm_cost_usd IS NOT NULL));


--
-- Name: idx_loc_usage_ledger_org_period_user_time; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_loc_usage_ledger_org_period_user_time ON public.loc_usage_ledger USING btree (org_id, billing_period_start, user_id, accounted_at DESC) WHERE ((status)::text = 'accounted'::text);


--
-- Name: idx_loc_usage_ledger_org_review; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_loc_usage_ledger_org_review ON public.loc_usage_ledger USING btree (org_id, review_id) WHERE (review_id IS NOT NULL);


--
-- Name: idx_loc_usage_ledger_org_time; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_loc_usage_ledger_org_time ON public.loc_usage_ledger USING btree (org_id, accounted_at DESC);


--
-- Name: idx_loc_usage_ledger_org_user; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_loc_usage_ledger_org_user ON public.loc_usage_ledger USING btree (org_id, user_id) WHERE (user_id IS NOT NULL);


--
-- Name: idx_newrelic_entity_links_org_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_newrelic_entity_links_org_id ON public.newrelic_entity_links USING btree (org_id);


--
-- Name: idx_newrelic_entity_links_repo_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_newrelic_entity_links_repo_id ON public.newrelic_entity_links USING btree (repository_id);


--
-- Name: idx_newrelic_signals_entity; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_newrelic_signals_entity ON public.newrelic_signals USING btree (entity_guid, signal_type);


--
-- Name: idx_newrelic_signals_org_window; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_newrelic_signals_org_window ON public.newrelic_signals USING btree (org_id, window_start);


--
-- Name: idx_newrelic_signals_repo_file; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_newrelic_signals_repo_file ON public.newrelic_signals USING btree (repository_id, file_path);


--
-- Name: idx_org_billing_current_plan; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_org_billing_current_plan ON public.org_billing_state USING btree (current_plan_code);


--
-- Name: idx_org_billing_scheduled_effective; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_org_billing_scheduled_effective ON public.org_billing_state USING btree (scheduled_plan_effective_at) WHERE (scheduled_plan_effective_at IS NOT NULL);


--
-- Name: idx_org_discord_configs_enabled; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_org_discord_configs_enabled ON public.org_discord_configs USING btree (enabled);


--
-- Name: idx_org_discord_configs_guild_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_org_discord_configs_guild_id ON public.org_discord_configs USING btree (guild_id);


--
-- Name: idx_org_discord_configs_org_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_org_discord_configs_org_id ON public.org_discord_configs USING btree (org_id);


--
-- Name: idx_org_slack_configs_enabled; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_org_slack_configs_enabled ON public.org_slack_configs USING btree (enabled);


--
-- Name: idx_org_slack_configs_org_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_org_slack_configs_org_id ON public.org_slack_configs USING btree (org_id);


--
-- Name: idx_org_slack_configs_team_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_org_slack_configs_team_id ON public.org_slack_configs USING btree (team_id);


--
-- Name: idx_org_sso_configs_org_enabled; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_org_sso_configs_org_enabled ON public.org_sso_configs USING btree (org_id) WHERE (enabled = true);


--
-- Name: idx_org_teams_configs_enabled; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_org_teams_configs_enabled ON public.org_teams_configs USING btree (enabled);


--
-- Name: idx_org_teams_configs_org_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_org_teams_configs_org_id ON public.org_teams_configs USING btree (org_id);


--
-- Name: idx_orgs_active; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_orgs_active ON public.orgs USING btree (is_active, created_at);


--
-- Name: idx_orgs_plan; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_orgs_plan ON public.orgs USING btree (subscription_plan, is_active);


--
-- Name: idx_orgs_settings; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_orgs_settings ON public.orgs USING gin (settings) WHERE (settings IS NOT NULL);


--
-- Name: idx_pac_org; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_pac_org ON public.prompt_application_context USING btree (org_id);


--
-- Name: idx_pac_targeting; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_pac_targeting ON public.prompt_application_context USING btree (org_id, ai_connector_id, integration_token_id, group_identifier, repository);


--
-- Name: idx_plan_catalog_active_rank; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_plan_catalog_active_rank ON public.plan_catalog USING btree (active, rank);


--
-- Name: idx_pull_requests_last_synced_at; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_pull_requests_last_synced_at ON public.pull_requests USING btree (last_synced_at);


--
-- Name: idx_pull_requests_org_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_pull_requests_org_id ON public.pull_requests USING btree (org_id);


--
-- Name: idx_pull_requests_org_state; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_pull_requests_org_state ON public.pull_requests USING btree (org_id, state);


--
-- Name: idx_pull_requests_repository_state; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_pull_requests_repository_state ON public.pull_requests USING btree (repository_id, state);


--
-- Name: idx_push_subscriptions_user_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_push_subscriptions_user_id ON public.push_subscriptions USING btree (user_id);


--
-- Name: idx_quota_batch_settlements_org_idempotency; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_quota_batch_settlements_org_idempotency ON public.quota_batch_settlements USING btree (org_id, idempotency_key);


--
-- Name: idx_quota_batch_settlements_org_time; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_quota_batch_settlements_org_time ON public.quota_batch_settlements USING btree (org_id, accounted_at DESC);


--
-- Name: idx_quota_operation_aggregates_org_time; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_quota_operation_aggregates_org_time ON public.quota_operation_aggregates USING btree (org_id, finalized_at DESC);


--
-- Name: idx_quota_policy_catalog_lookup; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_quota_policy_catalog_lookup ON public.quota_policy_catalog USING btree (plan_code, provider_key) WHERE (active = true);


--
-- Name: idx_recent_activity_created_at; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_recent_activity_created_at ON public.recent_activity USING btree (created_at DESC);


--
-- Name: idx_recent_activity_dashboard; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_recent_activity_dashboard ON public.recent_activity USING btree (created_at DESC, activity_type);


--
-- Name: idx_recent_activity_org_created; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_recent_activity_org_created ON public.recent_activity USING btree (org_id, created_at DESC);


--
-- Name: idx_recent_activity_org_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_recent_activity_org_id ON public.recent_activity USING btree (org_id);


--
-- Name: idx_recent_activity_org_type; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_recent_activity_org_type ON public.recent_activity USING btree (org_id, activity_type);


--
-- Name: idx_recent_activity_review_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_recent_activity_review_id ON public.recent_activity USING btree (review_id);


--
-- Name: idx_recent_activity_type; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_recent_activity_type ON public.recent_activity USING btree (activity_type);


--
-- Name: idx_repo_security_standards_org; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_repo_security_standards_org ON public.repo_security_standards USING btree (org_id);


--
-- Name: idx_repositories_connector_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_repositories_connector_id ON public.repositories USING btree (connector_id);


--
-- Name: idx_repositories_last_synced_at; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_repositories_last_synced_at ON public.repositories USING btree (last_synced_at);


--
-- Name: idx_repositories_org_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_repositories_org_id ON public.repositories USING btree (org_id);


--
-- Name: idx_repositories_org_provider; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_repositories_org_provider ON public.repositories USING btree (org_id, provider);


--
-- Name: idx_repository_relations_org_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_repository_relations_org_id ON public.repository_relations USING btree (org_id);


--
-- Name: idx_repository_relations_related_repo_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_repository_relations_related_repo_id ON public.repository_relations USING btree (related_repository_id);


--
-- Name: idx_repository_relations_repository_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_repository_relations_repository_id ON public.repository_relations USING btree (repository_id);


--
-- Name: idx_review_commits_org_ref; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_review_commits_org_ref ON public.review_commits USING btree (org_id, ref);


--
-- Name: idx_review_commits_review_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_review_commits_review_id ON public.review_commits USING btree (review_id);


--
-- Name: idx_review_events_org_ts; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_review_events_org_ts ON public.review_events USING btree (org_id, ts);


--
-- Name: idx_review_events_review_ts; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_review_events_review_ts ON public.review_events USING btree (review_id, ts);


--
-- Name: idx_review_events_type; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_review_events_type ON public.review_events USING btree (review_id, event_type, ts DESC);


--
-- Name: idx_review_feedback_created_at; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_review_feedback_created_at ON public.review_feedback USING btree (created_at DESC);


--
-- Name: idx_review_feedback_org_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_review_feedback_org_id ON public.review_feedback USING btree (org_id);


--
-- Name: idx_review_feedback_review_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_review_feedback_review_id ON public.review_feedback USING btree (review_id) WHERE (review_id IS NOT NULL);


--
-- Name: idx_review_feedback_vote_type; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_review_feedback_vote_type ON public.review_feedback USING btree (vote_type);


--
-- Name: idx_review_outcomes_org_created; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_review_outcomes_org_created ON public.review_outcomes USING btree (org_id, created_at DESC);


--
-- Name: idx_review_outcomes_review; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_review_outcomes_review ON public.review_outcomes USING btree (review_id);


--
-- Name: idx_review_policy_log_org; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_review_policy_log_org ON public.review_policy_log USING btree (org_id, created_at DESC);


--
-- Name: idx_review_policy_log_review; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_review_policy_log_review ON public.review_policy_log USING btree (review_id);


--
-- Name: idx_review_policy_overrides_org; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_review_policy_overrides_org ON public.review_policy_overrides USING btree (org_id, created_at DESC);


--
-- Name: idx_review_policy_overrides_review; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_review_policy_overrides_review ON public.review_policy_overrides USING btree (review_id);


--
-- Name: idx_review_security_findings_review; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_review_security_findings_review ON public.review_security_findings USING btree (org_id, review_id);


--
-- Name: idx_review_security_findings_standard; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_review_security_findings_standard ON public.review_security_findings USING btree (org_id, standard_id);


--
-- Name: idx_review_share_links_review; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_review_share_links_review ON public.review_share_links USING btree (org_id, review_id);


--
-- Name: idx_reviews_connector_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_reviews_connector_id ON public.reviews USING btree (connector_id);


--
-- Name: idx_reviews_created_at; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_reviews_created_at ON public.reviews USING btree (created_at DESC);


--
-- Name: idx_reviews_org_connector; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_reviews_org_connector ON public.reviews USING btree (org_id, connector_id);


--
-- Name: idx_reviews_org_created; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_reviews_org_created ON public.reviews USING btree (org_id, created_at DESC);


--
-- Name: idx_reviews_org_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_reviews_org_id ON public.reviews USING btree (org_id);


--
-- Name: idx_reviews_org_status; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_reviews_org_status ON public.reviews USING btree (org_id, status);


--
-- Name: idx_reviews_provider; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_reviews_provider ON public.reviews USING btree (provider);


--
-- Name: idx_reviews_pull_request_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_reviews_pull_request_id ON public.reviews USING btree (pull_request_id);


--
-- Name: idx_reviews_repository; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_reviews_repository ON public.reviews USING btree (repository);


--
-- Name: idx_reviews_status; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_reviews_status ON public.reviews USING btree (status);


--
-- Name: idx_risk_feature_snapshots_org; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_risk_feature_snapshots_org ON public.risk_feature_snapshots USING btree (org_id, created_at DESC);


--
-- Name: idx_risk_feature_snapshots_review; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_risk_feature_snapshots_review ON public.risk_feature_snapshots USING btree (review_id);


--
-- Name: idx_risk_model_versions_org_active; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_risk_model_versions_org_active ON public.risk_model_versions USING btree (org_id) WHERE is_active;


--
-- Name: idx_scan_certificates_review; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_scan_certificates_review ON public.scan_certificates USING btree (org_id, review_id);


--
-- Name: idx_scheduled_review_configs_due; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_scheduled_review_configs_due ON public.scheduled_review_configs USING btree (next_run_at) WHERE (enabled = true);


--
-- Name: idx_scheduled_review_configs_org_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_scheduled_review_configs_org_id ON public.scheduled_review_configs USING btree (org_id);


--
-- Name: idx_scheduled_review_runs_config_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_scheduled_review_runs_config_id ON public.scheduled_review_runs USING btree (config_id, started_at DESC);


--
-- Name: idx_scim_tokens_org_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_scim_tokens_org_id ON public.scim_tokens USING btree (org_id);


--
-- Name: idx_security_cwe_controls_control; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_security_cwe_controls_control ON public.security_cwe_controls USING btree (control_id);


--
-- Name: idx_security_finding_triage_review; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_security_finding_triage_review ON public.security_finding_triage USING btree (org_id, review_id, file_path, line_number, cwe_id, id);


--
-- Name: idx_sentry_file_signals_org_window; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_sentry_file_signals_org_window ON public.sentry_file_signals USING btree (org_id, window_start);


--
-- Name: idx_sentry_file_signals_repo_file; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_sentry_file_signals_repo_file ON public.sentry_file_signals USING btree (repository_id, file_path);


--
-- Name: idx_sentry_project_links_org_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_sentry_project_links_org_id ON public.sentry_project_links USING btree (org_id);


--
-- Name: idx_sso_identities_user_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_sso_identities_user_id ON public.sso_identities USING btree (user_id);


--
-- Name: idx_subscription_payments_captured; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_subscription_payments_captured ON public.subscription_payments USING btree (captured_at) WHERE (captured_at IS NOT NULL);


--
-- Name: idx_subscription_payments_captured_bool; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_subscription_payments_captured_bool ON public.subscription_payments USING btree (captured);


--
-- Name: idx_subscription_payments_razorpay; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_subscription_payments_razorpay ON public.subscription_payments USING btree (razorpay_payment_id);


--
-- Name: idx_subscription_payments_status; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_subscription_payments_status ON public.subscription_payments USING btree (status);


--
-- Name: idx_subscription_payments_subscription; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_subscription_payments_subscription ON public.subscription_payments USING btree (subscription_id);


--
-- Name: idx_subscriptions_org; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_subscriptions_org ON public.subscriptions USING btree (org_id);


--
-- Name: idx_subscriptions_owner; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_subscriptions_owner ON public.subscriptions USING btree (owner_user_id);


--
-- Name: idx_subscriptions_payment_status; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_subscriptions_payment_status ON public.subscriptions USING btree (last_payment_status);


--
-- Name: idx_subscriptions_payment_verified; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_subscriptions_payment_verified ON public.subscriptions USING btree (payment_verified);


--
-- Name: idx_subscriptions_razorpay; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_subscriptions_razorpay ON public.subscriptions USING btree (razorpay_subscription_id);


--
-- Name: idx_subscriptions_short_url; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_subscriptions_short_url ON public.subscriptions USING btree (short_url) WHERE (short_url IS NOT NULL);


--
-- Name: idx_subscriptions_status; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_subscriptions_status ON public.subscriptions USING btree (status);


--
-- Name: idx_trial_eligibility_consumed; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_trial_eligibility_consumed ON public.trial_eligibility USING btree (consumed, consumed_at DESC);


--
-- Name: idx_trial_eligibility_reservation_expires; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_trial_eligibility_reservation_expires ON public.trial_eligibility USING btree (reservation_expires_at) WHERE (reservation_expires_at IS NOT NULL);


--
-- Name: idx_upgrade_payment_attempts_execute_key; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_upgrade_payment_attempts_execute_key ON public.upgrade_payment_attempts USING btree (execute_idempotency_key) WHERE (execute_idempotency_key IS NOT NULL);


--
-- Name: idx_upgrade_payment_attempts_order; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_upgrade_payment_attempts_order ON public.upgrade_payment_attempts USING btree (razorpay_order_id);


--
-- Name: idx_upgrade_payment_attempts_org_preview; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_upgrade_payment_attempts_org_preview ON public.upgrade_payment_attempts USING btree (org_id, preview_token_sha256);


--
-- Name: idx_upgrade_payment_attempts_payment; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_upgrade_payment_attempts_payment ON public.upgrade_payment_attempts USING btree (razorpay_payment_id) WHERE (razorpay_payment_id IS NOT NULL);


--
-- Name: idx_upgrade_payment_attempts_request; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_upgrade_payment_attempts_request ON public.upgrade_payment_attempts USING btree (upgrade_request_id) WHERE (upgrade_request_id IS NOT NULL);


--
-- Name: idx_upgrade_payment_attempts_status; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_upgrade_payment_attempts_status ON public.upgrade_payment_attempts USING btree (status);


--
-- Name: idx_upgrade_replacement_cutovers_cutover_at; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_upgrade_replacement_cutovers_cutover_at ON public.upgrade_replacement_cutovers USING btree (cutover_at, status);


--
-- Name: idx_upgrade_replacement_cutovers_next_retry; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_upgrade_replacement_cutovers_next_retry ON public.upgrade_replacement_cutovers USING btree (next_retry_at) WHERE (next_retry_at IS NOT NULL);


--
-- Name: idx_upgrade_replacement_cutovers_org_status; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_upgrade_replacement_cutovers_org_status ON public.upgrade_replacement_cutovers USING btree (org_id, status, updated_at DESC);


--
-- Name: idx_upgrade_requests_customer_state; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_upgrade_requests_customer_state ON public.upgrade_requests USING btree (org_id, customer_state, updated_at DESC) WHERE (customer_state IS NOT NULL);


--
-- Name: idx_upgrade_requests_order; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_upgrade_requests_order ON public.upgrade_requests USING btree (razorpay_order_id) WHERE (razorpay_order_id IS NOT NULL);


--
-- Name: idx_upgrade_requests_org_created; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_upgrade_requests_org_created ON public.upgrade_requests USING btree (org_id, created_at DESC);


--
-- Name: idx_upgrade_requests_org_status; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_upgrade_requests_org_status ON public.upgrade_requests USING btree (org_id, current_status, updated_at DESC);


--
-- Name: idx_upgrade_requests_payment; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_upgrade_requests_payment ON public.upgrade_requests USING btree (razorpay_payment_id) WHERE (razorpay_payment_id IS NOT NULL);


--
-- Name: idx_upgrade_requests_pending_apply; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_upgrade_requests_pending_apply ON public.upgrade_requests USING btree (current_status, plan_grant_applied, updated_at) WHERE (((current_status)::text = 'resolved'::text) AND (plan_grant_applied = false));


--
-- Name: idx_upgrade_requests_subscription; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_upgrade_requests_subscription ON public.upgrade_requests USING btree (razorpay_subscription_id) WHERE (razorpay_subscription_id IS NOT NULL);


--
-- Name: idx_user_identities_lookup; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_user_identities_lookup ON public.user_identities USING btree (org_id, kind, value);


--
-- Name: idx_user_identities_org_user; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_user_identities_org_user ON public.user_identities USING btree (org_id, user_id);


--
-- Name: idx_user_role_history_changed_by; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_user_role_history_changed_by ON public.user_role_history USING btree (changed_by_user_id, created_at);


--
-- Name: idx_user_role_history_org; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_user_role_history_org ON public.user_role_history USING btree (org_id, created_at);


--
-- Name: idx_user_role_history_user; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_user_role_history_user ON public.user_role_history USING btree (user_id, created_at);


--
-- Name: idx_user_roles_license_expires; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_user_roles_license_expires ON public.user_roles USING btree (license_expires_at) WHERE (license_expires_at IS NOT NULL);


--
-- Name: idx_user_roles_org_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_user_roles_org_id ON public.user_roles USING btree (org_id);


--
-- Name: idx_user_roles_plan_type; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_user_roles_plan_type ON public.user_roles USING btree (plan_type);


--
-- Name: idx_user_roles_subscription; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_user_roles_subscription ON public.user_roles USING btree (active_subscription_id) WHERE (active_subscription_id IS NOT NULL);


--
-- Name: idx_user_roles_user_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_user_roles_user_id ON public.user_roles USING btree (user_id);


--
-- Name: idx_user_roles_user_org; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_user_roles_user_org ON public.user_roles USING btree (user_id, org_id);


--
-- Name: idx_users_created_by; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_users_created_by ON public.users USING btree (created_by_user_id, created_at DESC);


--
-- Name: idx_users_email; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_users_email ON public.users USING btree (email);


--
-- Name: idx_users_last_login; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_users_last_login ON public.users USING btree (last_login_at DESC) WHERE (is_active = true);


--
-- Name: idx_users_onboarding_api_key; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_users_onboarding_api_key ON public.users USING btree (onboarding_api_key) WHERE (onboarding_api_key IS NOT NULL);


--
-- Name: idx_users_org_active; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_users_org_active ON public.users USING btree (id) WHERE (is_active = true);


--
-- Name: idx_users_password_reset; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_users_password_reset ON public.users USING btree (id) WHERE (password_reset_required = true);


--
-- Name: idx_webhook_registry_integration_token_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_webhook_registry_integration_token_id ON public.webhook_registry USING btree (integration_token_id);


--
-- Name: idx_webhook_registry_org_id; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_webhook_registry_org_id ON public.webhook_registry USING btree (org_id);


--
-- Name: idx_webhook_registry_org_provider; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_webhook_registry_org_provider ON public.webhook_registry USING btree (org_id, provider);


--
-- Name: idx_webhook_registry_org_status; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_webhook_registry_org_status ON public.webhook_registry USING btree (org_id, status);


--
-- Name: idx_webhook_registry_provider_project; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_webhook_registry_provider_project ON public.webhook_registry USING btree (provider, provider_project_id);


--
-- Name: river_job_args_index; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX river_job_args_index ON public.river_job USING gin (args jsonb_path_ops);


--
-- Name: river_job_kind; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX river_job_kind ON public.river_job USING btree (kind);


--
-- Name: river_job_prioritized_fetching_index; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX river_job_prioritized_fetching_index ON public.river_job USING btree (state, queue, priority, scheduled_at, id);


--
-- Name: river_job_scheduled_at_index; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX river_job_scheduled_at_index ON public.river_job USING btree (scheduled_at) WHERE (state = 'scheduled'::public.river_job_state);


--
-- Name: river_job_state_and_finalized_at_index; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX river_job_state_and_finalized_at_index ON public.river_job USING btree (state, finalized_at) WHERE (finalized_at IS NOT NULL);


--
-- Name: river_job_unique_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX river_job_unique_idx ON public.river_job USING btree (unique_key) WHERE ((unique_key IS NOT NULL) AND (unique_states IS NOT NULL) AND public.river_job_state_in_bitmask(unique_states, state));


--
-- Name: uq_appsumo_licenses_bound_org; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX uq_appsumo_licenses_bound_org ON public.appsumo_licenses USING btree (org_id) WHERE ((org_id IS NOT NULL) AND (status <> 'deactivated'::text) AND (superseded_by IS NULL));


--
-- Name: uq_datadog_signals_window; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX uq_datadog_signals_window ON public.datadog_signals USING btree (repository_id, service_name, signal_type, COALESCE(file_path, ''::text), COALESCE(function_name, ''::text), COALESCE(peer_service, ''::text), window_start);


--
-- Name: uq_integration_tokens_github_app_installation_org; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX uq_integration_tokens_github_app_installation_org ON public.integration_tokens USING btree (provider_url, provider_app_id, org_id) WHERE (token_type = 'GITHUB_APP'::text);


--
-- Name: uq_newrelic_signals_window; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX uq_newrelic_signals_window ON public.newrelic_signals USING btree (entity_guid, signal_type, COALESCE(file_path, ''::text), COALESCE(function_name, ''::text), window_start);


--
-- Name: uq_pull_requests_repo_number; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX uq_pull_requests_repo_number ON public.pull_requests USING btree (repository_id, number);


--
-- Name: uq_system_default_ai_configs_active_tier; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX uq_system_default_ai_configs_active_tier ON public.system_default_ai_configs USING btree (tier_name) WHERE is_active;


--
-- Name: ux_license_state_singleton; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX ux_license_state_singleton ON public.license_state USING btree (id);


--
-- Name: audit_events_2026_10_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_id ATTACH PARTITION public.audit_events_2026_10_id_idx;


--
-- Name: audit_events_2026_10_org_id_action_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_action_time ATTACH PARTITION public.audit_events_2026_10_org_id_action_occurred_at_idx;


--
-- Name: audit_events_2026_10_org_id_actor_user_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_actor_time ATTACH PARTITION public.audit_events_2026_10_org_id_actor_user_id_occurred_at_idx;


--
-- Name: audit_events_2026_10_org_id_category_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_category_time ATTACH PARTITION public.audit_events_2026_10_org_id_category_occurred_at_idx;


--
-- Name: audit_events_2026_10_org_id_occurred_at_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_time ATTACH PARTITION public.audit_events_2026_10_org_id_occurred_at_id_idx;


--
-- Name: audit_events_2026_10_org_id_outcome_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_outcome_time ATTACH PARTITION public.audit_events_2026_10_org_id_outcome_occurred_at_idx;


--
-- Name: audit_events_2026_10_org_id_seq_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_seq ATTACH PARTITION public.audit_events_2026_10_org_id_seq_idx;


--
-- Name: audit_events_2026_10_org_id_severity_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_severity_time ATTACH PARTITION public.audit_events_2026_10_org_id_severity_occurred_at_idx;


--
-- Name: audit_events_2026_10_pkey; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.audit_events_pkey ATTACH PARTITION public.audit_events_2026_10_pkey;


--
-- Name: audit_events_2026_10_source_legacy_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.uq_audit_events_legacy ATTACH PARTITION public.audit_events_2026_10_source_legacy_id_occurred_at_idx;


--
-- Name: audit_events_2026_11_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_id ATTACH PARTITION public.audit_events_2026_11_id_idx;


--
-- Name: audit_events_2026_11_org_id_action_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_action_time ATTACH PARTITION public.audit_events_2026_11_org_id_action_occurred_at_idx;


--
-- Name: audit_events_2026_11_org_id_actor_user_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_actor_time ATTACH PARTITION public.audit_events_2026_11_org_id_actor_user_id_occurred_at_idx;


--
-- Name: audit_events_2026_11_org_id_category_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_category_time ATTACH PARTITION public.audit_events_2026_11_org_id_category_occurred_at_idx;


--
-- Name: audit_events_2026_11_org_id_occurred_at_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_time ATTACH PARTITION public.audit_events_2026_11_org_id_occurred_at_id_idx;


--
-- Name: audit_events_2026_11_org_id_outcome_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_outcome_time ATTACH PARTITION public.audit_events_2026_11_org_id_outcome_occurred_at_idx;


--
-- Name: audit_events_2026_11_org_id_seq_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_seq ATTACH PARTITION public.audit_events_2026_11_org_id_seq_idx;


--
-- Name: audit_events_2026_11_org_id_severity_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_severity_time ATTACH PARTITION public.audit_events_2026_11_org_id_severity_occurred_at_idx;


--
-- Name: audit_events_2026_11_pkey; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.audit_events_pkey ATTACH PARTITION public.audit_events_2026_11_pkey;


--
-- Name: audit_events_2026_11_source_legacy_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.uq_audit_events_legacy ATTACH PARTITION public.audit_events_2026_11_source_legacy_id_occurred_at_idx;


--
-- Name: audit_events_2026_12_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_id ATTACH PARTITION public.audit_events_2026_12_id_idx;


--
-- Name: audit_events_2026_12_org_id_action_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_action_time ATTACH PARTITION public.audit_events_2026_12_org_id_action_occurred_at_idx;


--
-- Name: audit_events_2026_12_org_id_actor_user_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_actor_time ATTACH PARTITION public.audit_events_2026_12_org_id_actor_user_id_occurred_at_idx;


--
-- Name: audit_events_2026_12_org_id_category_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_category_time ATTACH PARTITION public.audit_events_2026_12_org_id_category_occurred_at_idx;


--
-- Name: audit_events_2026_12_org_id_occurred_at_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_time ATTACH PARTITION public.audit_events_2026_12_org_id_occurred_at_id_idx;


--
-- Name: audit_events_2026_12_org_id_outcome_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_outcome_time ATTACH PARTITION public.audit_events_2026_12_org_id_outcome_occurred_at_idx;


--
-- Name: audit_events_2026_12_org_id_seq_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_seq ATTACH PARTITION public.audit_events_2026_12_org_id_seq_idx;


--
-- Name: audit_events_2026_12_org_id_severity_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_severity_time ATTACH PARTITION public.audit_events_2026_12_org_id_severity_occurred_at_idx;


--
-- Name: audit_events_2026_12_pkey; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.audit_events_pkey ATTACH PARTITION public.audit_events_2026_12_pkey;


--
-- Name: audit_events_2026_12_source_legacy_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.uq_audit_events_legacy ATTACH PARTITION public.audit_events_2026_12_source_legacy_id_occurred_at_idx;


--
-- Name: audit_events_2027_01_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_id ATTACH PARTITION public.audit_events_2027_01_id_idx;


--
-- Name: audit_events_2027_01_org_id_action_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_action_time ATTACH PARTITION public.audit_events_2027_01_org_id_action_occurred_at_idx;


--
-- Name: audit_events_2027_01_org_id_actor_user_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_actor_time ATTACH PARTITION public.audit_events_2027_01_org_id_actor_user_id_occurred_at_idx;


--
-- Name: audit_events_2027_01_org_id_category_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_category_time ATTACH PARTITION public.audit_events_2027_01_org_id_category_occurred_at_idx;


--
-- Name: audit_events_2027_01_org_id_occurred_at_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_time ATTACH PARTITION public.audit_events_2027_01_org_id_occurred_at_id_idx;


--
-- Name: audit_events_2027_01_org_id_outcome_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_outcome_time ATTACH PARTITION public.audit_events_2027_01_org_id_outcome_occurred_at_idx;


--
-- Name: audit_events_2027_01_org_id_seq_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_seq ATTACH PARTITION public.audit_events_2027_01_org_id_seq_idx;


--
-- Name: audit_events_2027_01_org_id_severity_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_severity_time ATTACH PARTITION public.audit_events_2027_01_org_id_severity_occurred_at_idx;


--
-- Name: audit_events_2027_01_pkey; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.audit_events_pkey ATTACH PARTITION public.audit_events_2027_01_pkey;


--
-- Name: audit_events_2027_01_source_legacy_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.uq_audit_events_legacy ATTACH PARTITION public.audit_events_2027_01_source_legacy_id_occurred_at_idx;


--
-- Name: audit_events_2027_02_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_id ATTACH PARTITION public.audit_events_2027_02_id_idx;


--
-- Name: audit_events_2027_02_org_id_action_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_action_time ATTACH PARTITION public.audit_events_2027_02_org_id_action_occurred_at_idx;


--
-- Name: audit_events_2027_02_org_id_actor_user_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_actor_time ATTACH PARTITION public.audit_events_2027_02_org_id_actor_user_id_occurred_at_idx;


--
-- Name: audit_events_2027_02_org_id_category_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_category_time ATTACH PARTITION public.audit_events_2027_02_org_id_category_occurred_at_idx;


--
-- Name: audit_events_2027_02_org_id_occurred_at_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_time ATTACH PARTITION public.audit_events_2027_02_org_id_occurred_at_id_idx;


--
-- Name: audit_events_2027_02_org_id_outcome_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_outcome_time ATTACH PARTITION public.audit_events_2027_02_org_id_outcome_occurred_at_idx;


--
-- Name: audit_events_2027_02_org_id_seq_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_seq ATTACH PARTITION public.audit_events_2027_02_org_id_seq_idx;


--
-- Name: audit_events_2027_02_org_id_severity_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_severity_time ATTACH PARTITION public.audit_events_2027_02_org_id_severity_occurred_at_idx;


--
-- Name: audit_events_2027_02_pkey; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.audit_events_pkey ATTACH PARTITION public.audit_events_2027_02_pkey;


--
-- Name: audit_events_2027_02_source_legacy_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.uq_audit_events_legacy ATTACH PARTITION public.audit_events_2027_02_source_legacy_id_occurred_at_idx;


--
-- Name: audit_events_2027_03_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_id ATTACH PARTITION public.audit_events_2027_03_id_idx;


--
-- Name: audit_events_2027_03_org_id_action_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_action_time ATTACH PARTITION public.audit_events_2027_03_org_id_action_occurred_at_idx;


--
-- Name: audit_events_2027_03_org_id_actor_user_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_actor_time ATTACH PARTITION public.audit_events_2027_03_org_id_actor_user_id_occurred_at_idx;


--
-- Name: audit_events_2027_03_org_id_category_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_category_time ATTACH PARTITION public.audit_events_2027_03_org_id_category_occurred_at_idx;


--
-- Name: audit_events_2027_03_org_id_occurred_at_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_time ATTACH PARTITION public.audit_events_2027_03_org_id_occurred_at_id_idx;


--
-- Name: audit_events_2027_03_org_id_outcome_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_outcome_time ATTACH PARTITION public.audit_events_2027_03_org_id_outcome_occurred_at_idx;


--
-- Name: audit_events_2027_03_org_id_seq_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_seq ATTACH PARTITION public.audit_events_2027_03_org_id_seq_idx;


--
-- Name: audit_events_2027_03_org_id_severity_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_severity_time ATTACH PARTITION public.audit_events_2027_03_org_id_severity_occurred_at_idx;


--
-- Name: audit_events_2027_03_pkey; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.audit_events_pkey ATTACH PARTITION public.audit_events_2027_03_pkey;


--
-- Name: audit_events_2027_03_source_legacy_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.uq_audit_events_legacy ATTACH PARTITION public.audit_events_2027_03_source_legacy_id_occurred_at_idx;


--
-- Name: audit_events_2027_04_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_id ATTACH PARTITION public.audit_events_2027_04_id_idx;


--
-- Name: audit_events_2027_04_org_id_action_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_action_time ATTACH PARTITION public.audit_events_2027_04_org_id_action_occurred_at_idx;


--
-- Name: audit_events_2027_04_org_id_actor_user_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_actor_time ATTACH PARTITION public.audit_events_2027_04_org_id_actor_user_id_occurred_at_idx;


--
-- Name: audit_events_2027_04_org_id_category_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_category_time ATTACH PARTITION public.audit_events_2027_04_org_id_category_occurred_at_idx;


--
-- Name: audit_events_2027_04_org_id_occurred_at_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_time ATTACH PARTITION public.audit_events_2027_04_org_id_occurred_at_id_idx;


--
-- Name: audit_events_2027_04_org_id_outcome_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_outcome_time ATTACH PARTITION public.audit_events_2027_04_org_id_outcome_occurred_at_idx;


--
-- Name: audit_events_2027_04_org_id_seq_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_seq ATTACH PARTITION public.audit_events_2027_04_org_id_seq_idx;


--
-- Name: audit_events_2027_04_org_id_severity_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_severity_time ATTACH PARTITION public.audit_events_2027_04_org_id_severity_occurred_at_idx;


--
-- Name: audit_events_2027_04_pkey; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.audit_events_pkey ATTACH PARTITION public.audit_events_2027_04_pkey;


--
-- Name: audit_events_2027_04_source_legacy_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.uq_audit_events_legacy ATTACH PARTITION public.audit_events_2027_04_source_legacy_id_occurred_at_idx;


--
-- Name: audit_events_2027_05_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_id ATTACH PARTITION public.audit_events_2027_05_id_idx;


--
-- Name: audit_events_2027_05_org_id_action_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_action_time ATTACH PARTITION public.audit_events_2027_05_org_id_action_occurred_at_idx;


--
-- Name: audit_events_2027_05_org_id_actor_user_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_actor_time ATTACH PARTITION public.audit_events_2027_05_org_id_actor_user_id_occurred_at_idx;


--
-- Name: audit_events_2027_05_org_id_category_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_category_time ATTACH PARTITION public.audit_events_2027_05_org_id_category_occurred_at_idx;


--
-- Name: audit_events_2027_05_org_id_occurred_at_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_time ATTACH PARTITION public.audit_events_2027_05_org_id_occurred_at_id_idx;


--
-- Name: audit_events_2027_05_org_id_outcome_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_outcome_time ATTACH PARTITION public.audit_events_2027_05_org_id_outcome_occurred_at_idx;


--
-- Name: audit_events_2027_05_org_id_seq_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_seq ATTACH PARTITION public.audit_events_2027_05_org_id_seq_idx;


--
-- Name: audit_events_2027_05_org_id_severity_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_severity_time ATTACH PARTITION public.audit_events_2027_05_org_id_severity_occurred_at_idx;


--
-- Name: audit_events_2027_05_pkey; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.audit_events_pkey ATTACH PARTITION public.audit_events_2027_05_pkey;


--
-- Name: audit_events_2027_05_source_legacy_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.uq_audit_events_legacy ATTACH PARTITION public.audit_events_2027_05_source_legacy_id_occurred_at_idx;


--
-- Name: audit_events_2027_06_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_id ATTACH PARTITION public.audit_events_2027_06_id_idx;


--
-- Name: audit_events_2027_06_org_id_action_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_action_time ATTACH PARTITION public.audit_events_2027_06_org_id_action_occurred_at_idx;


--
-- Name: audit_events_2027_06_org_id_actor_user_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_actor_time ATTACH PARTITION public.audit_events_2027_06_org_id_actor_user_id_occurred_at_idx;


--
-- Name: audit_events_2027_06_org_id_category_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_category_time ATTACH PARTITION public.audit_events_2027_06_org_id_category_occurred_at_idx;


--
-- Name: audit_events_2027_06_org_id_occurred_at_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_time ATTACH PARTITION public.audit_events_2027_06_org_id_occurred_at_id_idx;


--
-- Name: audit_events_2027_06_org_id_outcome_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_outcome_time ATTACH PARTITION public.audit_events_2027_06_org_id_outcome_occurred_at_idx;


--
-- Name: audit_events_2027_06_org_id_seq_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_seq ATTACH PARTITION public.audit_events_2027_06_org_id_seq_idx;


--
-- Name: audit_events_2027_06_org_id_severity_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_severity_time ATTACH PARTITION public.audit_events_2027_06_org_id_severity_occurred_at_idx;


--
-- Name: audit_events_2027_06_pkey; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.audit_events_pkey ATTACH PARTITION public.audit_events_2027_06_pkey;


--
-- Name: audit_events_2027_06_source_legacy_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.uq_audit_events_legacy ATTACH PARTITION public.audit_events_2027_06_source_legacy_id_occurred_at_idx;


--
-- Name: audit_events_2027_07_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_id ATTACH PARTITION public.audit_events_2027_07_id_idx;


--
-- Name: audit_events_2027_07_org_id_action_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_action_time ATTACH PARTITION public.audit_events_2027_07_org_id_action_occurred_at_idx;


--
-- Name: audit_events_2027_07_org_id_actor_user_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_actor_time ATTACH PARTITION public.audit_events_2027_07_org_id_actor_user_id_occurred_at_idx;


--
-- Name: audit_events_2027_07_org_id_category_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_category_time ATTACH PARTITION public.audit_events_2027_07_org_id_category_occurred_at_idx;


--
-- Name: audit_events_2027_07_org_id_occurred_at_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_time ATTACH PARTITION public.audit_events_2027_07_org_id_occurred_at_id_idx;


--
-- Name: audit_events_2027_07_org_id_outcome_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_outcome_time ATTACH PARTITION public.audit_events_2027_07_org_id_outcome_occurred_at_idx;


--
-- Name: audit_events_2027_07_org_id_seq_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_seq ATTACH PARTITION public.audit_events_2027_07_org_id_seq_idx;


--
-- Name: audit_events_2027_07_org_id_severity_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_severity_time ATTACH PARTITION public.audit_events_2027_07_org_id_severity_occurred_at_idx;


--
-- Name: audit_events_2027_07_pkey; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.audit_events_pkey ATTACH PARTITION public.audit_events_2027_07_pkey;


--
-- Name: audit_events_2027_07_source_legacy_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.uq_audit_events_legacy ATTACH PARTITION public.audit_events_2027_07_source_legacy_id_occurred_at_idx;


--
-- Name: audit_events_2027_08_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_id ATTACH PARTITION public.audit_events_2027_08_id_idx;


--
-- Name: audit_events_2027_08_org_id_action_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_action_time ATTACH PARTITION public.audit_events_2027_08_org_id_action_occurred_at_idx;


--
-- Name: audit_events_2027_08_org_id_actor_user_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_actor_time ATTACH PARTITION public.audit_events_2027_08_org_id_actor_user_id_occurred_at_idx;


--
-- Name: audit_events_2027_08_org_id_category_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_category_time ATTACH PARTITION public.audit_events_2027_08_org_id_category_occurred_at_idx;


--
-- Name: audit_events_2027_08_org_id_occurred_at_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_time ATTACH PARTITION public.audit_events_2027_08_org_id_occurred_at_id_idx;


--
-- Name: audit_events_2027_08_org_id_outcome_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_outcome_time ATTACH PARTITION public.audit_events_2027_08_org_id_outcome_occurred_at_idx;


--
-- Name: audit_events_2027_08_org_id_seq_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_seq ATTACH PARTITION public.audit_events_2027_08_org_id_seq_idx;


--
-- Name: audit_events_2027_08_org_id_severity_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_severity_time ATTACH PARTITION public.audit_events_2027_08_org_id_severity_occurred_at_idx;


--
-- Name: audit_events_2027_08_pkey; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.audit_events_pkey ATTACH PARTITION public.audit_events_2027_08_pkey;


--
-- Name: audit_events_2027_08_source_legacy_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.uq_audit_events_legacy ATTACH PARTITION public.audit_events_2027_08_source_legacy_id_occurred_at_idx;


--
-- Name: audit_events_2027_09_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_id ATTACH PARTITION public.audit_events_2027_09_id_idx;


--
-- Name: audit_events_2027_09_org_id_action_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_action_time ATTACH PARTITION public.audit_events_2027_09_org_id_action_occurred_at_idx;


--
-- Name: audit_events_2027_09_org_id_actor_user_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_actor_time ATTACH PARTITION public.audit_events_2027_09_org_id_actor_user_id_occurred_at_idx;


--
-- Name: audit_events_2027_09_org_id_category_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_category_time ATTACH PARTITION public.audit_events_2027_09_org_id_category_occurred_at_idx;


--
-- Name: audit_events_2027_09_org_id_occurred_at_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_time ATTACH PARTITION public.audit_events_2027_09_org_id_occurred_at_id_idx;


--
-- Name: audit_events_2027_09_org_id_outcome_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_outcome_time ATTACH PARTITION public.audit_events_2027_09_org_id_outcome_occurred_at_idx;


--
-- Name: audit_events_2027_09_org_id_seq_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_seq ATTACH PARTITION public.audit_events_2027_09_org_id_seq_idx;


--
-- Name: audit_events_2027_09_org_id_severity_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_severity_time ATTACH PARTITION public.audit_events_2027_09_org_id_severity_occurred_at_idx;


--
-- Name: audit_events_2027_09_pkey; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.audit_events_pkey ATTACH PARTITION public.audit_events_2027_09_pkey;


--
-- Name: audit_events_2027_09_source_legacy_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.uq_audit_events_legacy ATTACH PARTITION public.audit_events_2027_09_source_legacy_id_occurred_at_idx;


--
-- Name: audit_events_2027_10_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_id ATTACH PARTITION public.audit_events_2027_10_id_idx;


--
-- Name: audit_events_2027_10_org_id_action_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_action_time ATTACH PARTITION public.audit_events_2027_10_org_id_action_occurred_at_idx;


--
-- Name: audit_events_2027_10_org_id_actor_user_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_actor_time ATTACH PARTITION public.audit_events_2027_10_org_id_actor_user_id_occurred_at_idx;


--
-- Name: audit_events_2027_10_org_id_category_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_category_time ATTACH PARTITION public.audit_events_2027_10_org_id_category_occurred_at_idx;


--
-- Name: audit_events_2027_10_org_id_occurred_at_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_time ATTACH PARTITION public.audit_events_2027_10_org_id_occurred_at_id_idx;


--
-- Name: audit_events_2027_10_org_id_outcome_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_outcome_time ATTACH PARTITION public.audit_events_2027_10_org_id_outcome_occurred_at_idx;


--
-- Name: audit_events_2027_10_org_id_seq_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_seq ATTACH PARTITION public.audit_events_2027_10_org_id_seq_idx;


--
-- Name: audit_events_2027_10_org_id_severity_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_severity_time ATTACH PARTITION public.audit_events_2027_10_org_id_severity_occurred_at_idx;


--
-- Name: audit_events_2027_10_pkey; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.audit_events_pkey ATTACH PARTITION public.audit_events_2027_10_pkey;


--
-- Name: audit_events_2027_10_source_legacy_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.uq_audit_events_legacy ATTACH PARTITION public.audit_events_2027_10_source_legacy_id_occurred_at_idx;


--
-- Name: audit_events_2027_11_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_id ATTACH PARTITION public.audit_events_2027_11_id_idx;


--
-- Name: audit_events_2027_11_org_id_action_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_action_time ATTACH PARTITION public.audit_events_2027_11_org_id_action_occurred_at_idx;


--
-- Name: audit_events_2027_11_org_id_actor_user_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_actor_time ATTACH PARTITION public.audit_events_2027_11_org_id_actor_user_id_occurred_at_idx;


--
-- Name: audit_events_2027_11_org_id_category_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_category_time ATTACH PARTITION public.audit_events_2027_11_org_id_category_occurred_at_idx;


--
-- Name: audit_events_2027_11_org_id_occurred_at_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_time ATTACH PARTITION public.audit_events_2027_11_org_id_occurred_at_id_idx;


--
-- Name: audit_events_2027_11_org_id_outcome_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_outcome_time ATTACH PARTITION public.audit_events_2027_11_org_id_outcome_occurred_at_idx;


--
-- Name: audit_events_2027_11_org_id_seq_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_seq ATTACH PARTITION public.audit_events_2027_11_org_id_seq_idx;


--
-- Name: audit_events_2027_11_org_id_severity_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_severity_time ATTACH PARTITION public.audit_events_2027_11_org_id_severity_occurred_at_idx;


--
-- Name: audit_events_2027_11_pkey; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.audit_events_pkey ATTACH PARTITION public.audit_events_2027_11_pkey;


--
-- Name: audit_events_2027_11_source_legacy_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.uq_audit_events_legacy ATTACH PARTITION public.audit_events_2027_11_source_legacy_id_occurred_at_idx;


--
-- Name: audit_events_2027_12_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_id ATTACH PARTITION public.audit_events_2027_12_id_idx;


--
-- Name: audit_events_2027_12_org_id_action_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_action_time ATTACH PARTITION public.audit_events_2027_12_org_id_action_occurred_at_idx;


--
-- Name: audit_events_2027_12_org_id_actor_user_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_actor_time ATTACH PARTITION public.audit_events_2027_12_org_id_actor_user_id_occurred_at_idx;


--
-- Name: audit_events_2027_12_org_id_category_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_category_time ATTACH PARTITION public.audit_events_2027_12_org_id_category_occurred_at_idx;


--
-- Name: audit_events_2027_12_org_id_occurred_at_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_time ATTACH PARTITION public.audit_events_2027_12_org_id_occurred_at_id_idx;


--
-- Name: audit_events_2027_12_org_id_outcome_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_outcome_time ATTACH PARTITION public.audit_events_2027_12_org_id_outcome_occurred_at_idx;


--
-- Name: audit_events_2027_12_org_id_seq_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_seq ATTACH PARTITION public.audit_events_2027_12_org_id_seq_idx;


--
-- Name: audit_events_2027_12_org_id_severity_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_severity_time ATTACH PARTITION public.audit_events_2027_12_org_id_severity_occurred_at_idx;


--
-- Name: audit_events_2027_12_pkey; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.audit_events_pkey ATTACH PARTITION public.audit_events_2027_12_pkey;


--
-- Name: audit_events_2027_12_source_legacy_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.uq_audit_events_legacy ATTACH PARTITION public.audit_events_2027_12_source_legacy_id_occurred_at_idx;


--
-- Name: audit_events_2028_01_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_id ATTACH PARTITION public.audit_events_2028_01_id_idx;


--
-- Name: audit_events_2028_01_org_id_action_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_action_time ATTACH PARTITION public.audit_events_2028_01_org_id_action_occurred_at_idx;


--
-- Name: audit_events_2028_01_org_id_actor_user_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_actor_time ATTACH PARTITION public.audit_events_2028_01_org_id_actor_user_id_occurred_at_idx;


--
-- Name: audit_events_2028_01_org_id_category_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_category_time ATTACH PARTITION public.audit_events_2028_01_org_id_category_occurred_at_idx;


--
-- Name: audit_events_2028_01_org_id_occurred_at_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_time ATTACH PARTITION public.audit_events_2028_01_org_id_occurred_at_id_idx;


--
-- Name: audit_events_2028_01_org_id_outcome_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_outcome_time ATTACH PARTITION public.audit_events_2028_01_org_id_outcome_occurred_at_idx;


--
-- Name: audit_events_2028_01_org_id_seq_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_seq ATTACH PARTITION public.audit_events_2028_01_org_id_seq_idx;


--
-- Name: audit_events_2028_01_org_id_severity_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_severity_time ATTACH PARTITION public.audit_events_2028_01_org_id_severity_occurred_at_idx;


--
-- Name: audit_events_2028_01_pkey; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.audit_events_pkey ATTACH PARTITION public.audit_events_2028_01_pkey;


--
-- Name: audit_events_2028_01_source_legacy_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.uq_audit_events_legacy ATTACH PARTITION public.audit_events_2028_01_source_legacy_id_occurred_at_idx;


--
-- Name: audit_events_default_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_id ATTACH PARTITION public.audit_events_default_id_idx;


--
-- Name: audit_events_default_org_id_action_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_action_time ATTACH PARTITION public.audit_events_default_org_id_action_occurred_at_idx;


--
-- Name: audit_events_default_org_id_actor_user_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_actor_time ATTACH PARTITION public.audit_events_default_org_id_actor_user_id_occurred_at_idx;


--
-- Name: audit_events_default_org_id_category_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_category_time ATTACH PARTITION public.audit_events_default_org_id_category_occurred_at_idx;


--
-- Name: audit_events_default_org_id_occurred_at_id_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_time ATTACH PARTITION public.audit_events_default_org_id_occurred_at_id_idx;


--
-- Name: audit_events_default_org_id_outcome_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_outcome_time ATTACH PARTITION public.audit_events_default_org_id_outcome_occurred_at_idx;


--
-- Name: audit_events_default_org_id_seq_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_seq ATTACH PARTITION public.audit_events_default_org_id_seq_idx;


--
-- Name: audit_events_default_org_id_severity_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.idx_audit_events_org_severity_time ATTACH PARTITION public.audit_events_default_org_id_severity_occurred_at_idx;


--
-- Name: audit_events_default_pkey; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.audit_events_pkey ATTACH PARTITION public.audit_events_default_pkey;


--
-- Name: audit_events_default_source_legacy_id_occurred_at_idx; Type: INDEX ATTACH; Schema: public; Owner: -
--

ALTER INDEX public.uq_audit_events_legacy ATTACH PARTITION public.audit_events_default_source_legacy_id_occurred_at_idx;


--
-- Name: audit_events audit_events_append_only_trigger; Type: TRIGGER; Schema: public; Owner: -
--

CREATE TRIGGER audit_events_append_only_trigger BEFORE DELETE OR UPDATE ON public.audit_events FOR EACH ROW EXECUTE FUNCTION public.audit_events_append_only();


--
-- Name: chat_conversations chat_conversations_search_update; Type: TRIGGER; Schema: public; Owner: -
--

CREATE TRIGGER chat_conversations_search_update BEFORE INSERT OR UPDATE OF title ON public.chat_conversations FOR EACH ROW EXECUTE FUNCTION public.chat_conversations_search_trigger();


--
-- Name: chat_messages chat_messages_search_update; Type: TRIGGER; Schema: public; Owner: -
--

CREATE TRIGGER chat_messages_search_update BEFORE INSERT OR UPDATE OF content ON public.chat_messages FOR EACH ROW EXECUTE FUNCTION public.chat_messages_search_trigger();


--
-- Name: orgs orgs_default_auto_approve_policy; Type: TRIGGER; Schema: public; Owner: -
--

CREATE TRIGGER orgs_default_auto_approve_policy AFTER INSERT ON public.orgs FOR EACH ROW EXECUTE FUNCTION public.create_default_auto_approve_policy();


--
-- Name: scan_certificates scan_certificates_no_update_delete; Type: TRIGGER; Schema: public; Owner: -
--

CREATE TRIGGER scan_certificates_no_update_delete BEFORE DELETE OR UPDATE ON public.scan_certificates FOR EACH ROW EXECUTE FUNCTION public.scan_certificates_append_only();


--
-- Name: security_finding_triage security_finding_triage_no_update_delete; Type: TRIGGER; Schema: public; Owner: -
--

CREATE TRIGGER security_finding_triage_no_update_delete BEFORE DELETE OR UPDATE ON public.security_finding_triage FOR EACH ROW EXECUTE FUNCTION public.security_finding_triage_append_only();


--
-- Name: ai_models trg_ai_models_updated_at; Type: TRIGGER; Schema: public; Owner: -
--

CREATE TRIGGER trg_ai_models_updated_at BEFORE UPDATE ON public.ai_models FOR EACH ROW EXECUTE FUNCTION public.ai_models_set_updated_at();


--
-- Name: license_seat_assignments trg_license_seat_assignments_updated_at; Type: TRIGGER; Schema: public; Owner: -
--

CREATE TRIGGER trg_license_seat_assignments_updated_at BEFORE UPDATE ON public.license_seat_assignments FOR EACH ROW EXECUTE FUNCTION public.license_seat_assignments_set_updated_at();


--
-- Name: license_state trg_license_state_updated_at; Type: TRIGGER; Schema: public; Owner: -
--

CREATE TRIGGER trg_license_state_updated_at BEFORE UPDATE ON public.license_state FOR EACH ROW EXECUTE FUNCTION public.license_state_set_updated_at();


--
-- Name: org_billing_state trg_org_billing_state_audit; Type: TRIGGER; Schema: public; Owner: -
--

CREATE TRIGGER trg_org_billing_state_audit AFTER UPDATE ON public.org_billing_state FOR EACH ROW EXECUTE FUNCTION public.log_org_billing_state_change();


--
-- Name: org_billing_state trg_org_billing_state_updated_at; Type: TRIGGER; Schema: public; Owner: -
--

CREATE TRIGGER trg_org_billing_state_updated_at BEFORE UPDATE ON public.org_billing_state FOR EACH ROW EXECUTE FUNCTION public.org_billing_state_set_updated_at();


--
-- Name: org_sso_configs trg_org_sso_configs_updated_at; Type: TRIGGER; Schema: public; Owner: -
--

CREATE TRIGGER trg_org_sso_configs_updated_at BEFORE UPDATE ON public.org_sso_configs FOR EACH ROW EXECUTE FUNCTION public.org_sso_configs_set_updated_at();


--
-- Name: plan_catalog trg_plan_catalog_updated_at; Type: TRIGGER; Schema: public; Owner: -
--

CREATE TRIGGER trg_plan_catalog_updated_at BEFORE UPDATE ON public.plan_catalog FOR EACH ROW EXECUTE FUNCTION public.plan_catalog_set_updated_at();


--
-- Name: quota_batch_settlements trg_quota_batch_settlements_updated_at; Type: TRIGGER; Schema: public; Owner: -
--

CREATE TRIGGER trg_quota_batch_settlements_updated_at BEFORE UPDATE ON public.quota_batch_settlements FOR EACH ROW EXECUTE FUNCTION public.quota_batch_settlements_set_updated_at();


--
-- Name: quota_operation_aggregates trg_quota_operation_aggregates_updated_at; Type: TRIGGER; Schema: public; Owner: -
--

CREATE TRIGGER trg_quota_operation_aggregates_updated_at BEFORE UPDATE ON public.quota_operation_aggregates FOR EACH ROW EXECUTE FUNCTION public.quota_operation_aggregates_set_updated_at();


--
-- Name: quota_policy_catalog trg_quota_policy_catalog_updated_at; Type: TRIGGER; Schema: public; Owner: -
--

CREATE TRIGGER trg_quota_policy_catalog_updated_at BEFORE UPDATE ON public.quota_policy_catalog FOR EACH ROW EXECUTE FUNCTION public.quota_policy_catalog_set_updated_at();


--
-- Name: sso_identities trg_sso_identities_updated_at; Type: TRIGGER; Schema: public; Owner: -
--

CREATE TRIGGER trg_sso_identities_updated_at BEFORE UPDATE ON public.sso_identities FOR EACH ROW EXECUTE FUNCTION public.set_sso_identities_updated_at();


--
-- Name: trial_eligibility trg_trial_eligibility_updated_at; Type: TRIGGER; Schema: public; Owner: -
--

CREATE TRIGGER trg_trial_eligibility_updated_at BEFORE UPDATE ON public.trial_eligibility FOR EACH ROW EXECUTE FUNCTION public.trial_eligibility_set_updated_at();


--
-- Name: ai_comments ai_comments_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.ai_comments
    ADD CONSTRAINT ai_comments_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: ai_comments ai_comments_review_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.ai_comments
    ADD CONSTRAINT ai_comments_review_id_fkey FOREIGN KEY (review_id) REFERENCES public.reviews(id) ON DELETE CASCADE;


--
-- Name: ai_connectors ai_connectors_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.ai_connectors
    ADD CONSTRAINT ai_connectors_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: api_keys api_keys_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.api_keys
    ADD CONSTRAINT api_keys_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: api_keys api_keys_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.api_keys
    ADD CONSTRAINT api_keys_user_id_fkey FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;


--
-- Name: appsumo_licenses appsumo_licenses_claimed_by_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.appsumo_licenses
    ADD CONSTRAINT appsumo_licenses_claimed_by_user_id_fkey FOREIGN KEY (claimed_by_user_id) REFERENCES public.users(id);


--
-- Name: appsumo_licenses appsumo_licenses_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.appsumo_licenses
    ADD CONSTRAINT appsumo_licenses_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: appsumo_licenses appsumo_licenses_released_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.appsumo_licenses
    ADD CONSTRAINT appsumo_licenses_released_org_id_fkey FOREIGN KEY (released_org_id) REFERENCES public.orgs(id);


--
-- Name: appsumo_redemptions appsumo_redemptions_consumed_by_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.appsumo_redemptions
    ADD CONSTRAINT appsumo_redemptions_consumed_by_user_id_fkey FOREIGN KEY (consumed_by_user_id) REFERENCES public.users(id);


--
-- Name: auth_tokens auth_tokens_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.auth_tokens
    ADD CONSTRAINT auth_tokens_user_id_fkey FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;


--
-- Name: auto_approve_policies auto_approve_policies_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.auto_approve_policies
    ADD CONSTRAINT auto_approve_policies_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: auto_approve_policies auto_approve_policies_repository_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.auto_approve_policies
    ADD CONSTRAINT auto_approve_policies_repository_id_fkey FOREIGN KEY (repository_id) REFERENCES public.repositories(id) ON DELETE CASCADE;


--
-- Name: billing_notification_outbox billing_notification_outbox_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.billing_notification_outbox
    ADD CONSTRAINT billing_notification_outbox_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: billing_notification_outbox billing_notification_outbox_recipient_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.billing_notification_outbox
    ADD CONSTRAINT billing_notification_outbox_recipient_user_id_fkey FOREIGN KEY (recipient_user_id) REFERENCES public.users(id) ON DELETE SET NULL;


--
-- Name: blast_radius_hunks blast_radius_hunks_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.blast_radius_hunks
    ADD CONSTRAINT blast_radius_hunks_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: blast_radius_hunks blast_radius_hunks_review_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.blast_radius_hunks
    ADD CONSTRAINT blast_radius_hunks_review_id_fkey FOREIGN KEY (review_id) REFERENCES public.reviews(id) ON DELETE CASCADE;


--
-- Name: chat_charts chat_charts_message_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.chat_charts
    ADD CONSTRAINT chat_charts_message_id_fkey FOREIGN KEY (message_id) REFERENCES public.chat_messages(id) ON DELETE CASCADE;


--
-- Name: chat_conversations chat_conversations_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.chat_conversations
    ADD CONSTRAINT chat_conversations_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: chat_conversations chat_conversations_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.chat_conversations
    ADD CONSTRAINT chat_conversations_user_id_fkey FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;


--
-- Name: chat_files chat_files_message_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.chat_files
    ADD CONSTRAINT chat_files_message_id_fkey FOREIGN KEY (message_id) REFERENCES public.chat_messages(id) ON DELETE CASCADE;


--
-- Name: chat_messages chat_messages_conversation_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.chat_messages
    ADD CONSTRAINT chat_messages_conversation_id_fkey FOREIGN KEY (conversation_id) REFERENCES public.chat_conversations(id) ON DELETE CASCADE;


--
-- Name: ci_rulesets ci_rulesets_created_by_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.ci_rulesets
    ADD CONSTRAINT ci_rulesets_created_by_fkey FOREIGN KEY (created_by) REFERENCES public.users(id);


--
-- Name: ci_rulesets ci_rulesets_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.ci_rulesets
    ADD CONSTRAINT ci_rulesets_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: dashboard_cache dashboard_cache_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.dashboard_cache
    ADD CONSTRAINT dashboard_cache_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: datadog_service_links datadog_service_links_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.datadog_service_links
    ADD CONSTRAINT datadog_service_links_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: datadog_service_links datadog_service_links_repository_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.datadog_service_links
    ADD CONSTRAINT datadog_service_links_repository_id_fkey FOREIGN KEY (repository_id) REFERENCES public.repositories(id) ON DELETE CASCADE;


--
-- Name: datadog_signals datadog_signals_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.datadog_signals
    ADD CONSTRAINT datadog_signals_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: datadog_signals datadog_signals_repository_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.datadog_signals
    ADD CONSTRAINT datadog_signals_repository_id_fkey FOREIGN KEY (repository_id) REFERENCES public.repositories(id) ON DELETE CASCADE;


--
-- Name: upgrade_payment_attempts fk_upgrade_payment_attempts_upgrade_request; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.upgrade_payment_attempts
    ADD CONSTRAINT fk_upgrade_payment_attempts_upgrade_request FOREIGN KEY (upgrade_request_id) REFERENCES public.upgrade_requests(upgrade_request_id) ON DELETE SET NULL;


--
-- Name: webhook_registry fk_webhook_registry_integration_token; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.webhook_registry
    ADD CONSTRAINT fk_webhook_registry_integration_token FOREIGN KEY (integration_token_id) REFERENCES public.integration_tokens(id) ON DELETE CASCADE;


--
-- Name: integration_tokens integration_tokens_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.integration_tokens
    ADD CONSTRAINT integration_tokens_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: learning_events learning_events_learning_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.learning_events
    ADD CONSTRAINT learning_events_learning_id_fkey FOREIGN KEY (learning_id) REFERENCES public.learnings(id) ON DELETE CASCADE;


--
-- Name: license_log license_log_actor_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.license_log
    ADD CONSTRAINT license_log_actor_id_fkey FOREIGN KEY (actor_id) REFERENCES public.users(id);


--
-- Name: license_log license_log_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.license_log
    ADD CONSTRAINT license_log_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: license_log license_log_subscription_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.license_log
    ADD CONSTRAINT license_log_subscription_id_fkey FOREIGN KEY (subscription_id) REFERENCES public.subscriptions(id);


--
-- Name: license_log license_log_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.license_log
    ADD CONSTRAINT license_log_user_id_fkey FOREIGN KEY (user_id) REFERENCES public.users(id);


--
-- Name: license_seat_assignments license_seat_assignments_assigned_by_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.license_seat_assignments
    ADD CONSTRAINT license_seat_assignments_assigned_by_user_id_fkey FOREIGN KEY (assigned_by_user_id) REFERENCES public.users(id) ON DELETE SET NULL;


--
-- Name: license_seat_assignments license_seat_assignments_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.license_seat_assignments
    ADD CONSTRAINT license_seat_assignments_user_id_fkey FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;


--
-- Name: loc_lifecycle_log loc_lifecycle_log_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.loc_lifecycle_log
    ADD CONSTRAINT loc_lifecycle_log_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: loc_lifecycle_log loc_lifecycle_log_plan_code_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.loc_lifecycle_log
    ADD CONSTRAINT loc_lifecycle_log_plan_code_fkey FOREIGN KEY (plan_code) REFERENCES public.plan_catalog(plan_code);


--
-- Name: loc_lifecycle_log loc_lifecycle_log_usage_ledger_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.loc_lifecycle_log
    ADD CONSTRAINT loc_lifecycle_log_usage_ledger_id_fkey FOREIGN KEY (usage_ledger_id) REFERENCES public.loc_usage_ledger(id) ON DELETE SET NULL;


--
-- Name: loc_usage_ledger loc_usage_ledger_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.loc_usage_ledger
    ADD CONSTRAINT loc_usage_ledger_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: loc_usage_ledger loc_usage_ledger_review_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.loc_usage_ledger
    ADD CONSTRAINT loc_usage_ledger_review_id_fkey FOREIGN KEY (review_id) REFERENCES public.reviews(id) ON DELETE SET NULL;


--
-- Name: loc_usage_ledger loc_usage_ledger_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.loc_usage_ledger
    ADD CONSTRAINT loc_usage_ledger_user_id_fkey FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE SET NULL;


--
-- Name: newrelic_entity_links newrelic_entity_links_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.newrelic_entity_links
    ADD CONSTRAINT newrelic_entity_links_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: newrelic_entity_links newrelic_entity_links_repository_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.newrelic_entity_links
    ADD CONSTRAINT newrelic_entity_links_repository_id_fkey FOREIGN KEY (repository_id) REFERENCES public.repositories(id) ON DELETE CASCADE;


--
-- Name: newrelic_signals newrelic_signals_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.newrelic_signals
    ADD CONSTRAINT newrelic_signals_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: newrelic_signals newrelic_signals_repository_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.newrelic_signals
    ADD CONSTRAINT newrelic_signals_repository_id_fkey FOREIGN KEY (repository_id) REFERENCES public.repositories(id) ON DELETE CASCADE;


--
-- Name: org_billing_state org_billing_state_current_plan_code_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_billing_state
    ADD CONSTRAINT org_billing_state_current_plan_code_fkey FOREIGN KEY (current_plan_code) REFERENCES public.plan_catalog(plan_code);


--
-- Name: org_billing_state org_billing_state_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_billing_state
    ADD CONSTRAINT org_billing_state_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: org_billing_state org_billing_state_scheduled_plan_code_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_billing_state
    ADD CONSTRAINT org_billing_state_scheduled_plan_code_fkey FOREIGN KEY (scheduled_plan_code) REFERENCES public.plan_catalog(plan_code);


--
-- Name: org_datadog_configs org_datadog_configs_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_datadog_configs
    ADD CONSTRAINT org_datadog_configs_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: org_discord_configs org_discord_configs_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_discord_configs
    ADD CONSTRAINT org_discord_configs_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: org_newrelic_configs org_newrelic_configs_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_newrelic_configs
    ADD CONSTRAINT org_newrelic_configs_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: org_review_ai_settings org_review_ai_settings_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_review_ai_settings
    ADD CONSTRAINT org_review_ai_settings_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: org_security_standards org_security_standards_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_security_standards
    ADD CONSTRAINT org_security_standards_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: org_security_standards org_security_standards_standard_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_security_standards
    ADD CONSTRAINT org_security_standards_standard_id_fkey FOREIGN KEY (standard_id) REFERENCES public.security_standards(id) ON DELETE CASCADE;


--
-- Name: org_sentry_configs org_sentry_configs_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_sentry_configs
    ADD CONSTRAINT org_sentry_configs_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: org_share_settings org_share_settings_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_share_settings
    ADD CONSTRAINT org_share_settings_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: org_slack_configs org_slack_configs_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_slack_configs
    ADD CONSTRAINT org_slack_configs_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: org_sso_configs org_sso_configs_created_by_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_sso_configs
    ADD CONSTRAINT org_sso_configs_created_by_user_id_fkey FOREIGN KEY (created_by_user_id) REFERENCES public.users(id) ON DELETE SET NULL;


--
-- Name: org_sso_configs org_sso_configs_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_sso_configs
    ADD CONSTRAINT org_sso_configs_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: org_teams_configs org_teams_configs_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.org_teams_configs
    ADD CONSTRAINT org_teams_configs_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: orgs orgs_created_by_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.orgs
    ADD CONSTRAINT orgs_created_by_user_id_fkey FOREIGN KEY (created_by_user_id) REFERENCES public.users(id) ON DELETE SET NULL;


--
-- Name: prompt_application_context prompt_application_context_ai_connector_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.prompt_application_context
    ADD CONSTRAINT prompt_application_context_ai_connector_id_fkey FOREIGN KEY (ai_connector_id) REFERENCES public.ai_connectors(id);


--
-- Name: prompt_application_context prompt_application_context_integration_token_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.prompt_application_context
    ADD CONSTRAINT prompt_application_context_integration_token_id_fkey FOREIGN KEY (integration_token_id) REFERENCES public.integration_tokens(id);


--
-- Name: prompt_application_context prompt_application_context_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.prompt_application_context
    ADD CONSTRAINT prompt_application_context_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: prompt_chunks prompt_chunks_application_context_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.prompt_chunks
    ADD CONSTRAINT prompt_chunks_application_context_id_fkey FOREIGN KEY (application_context_id) REFERENCES public.prompt_application_context(id) ON DELETE CASCADE;


--
-- Name: prompt_chunks prompt_chunks_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.prompt_chunks
    ADD CONSTRAINT prompt_chunks_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: pull_requests pull_requests_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.pull_requests
    ADD CONSTRAINT pull_requests_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: pull_requests pull_requests_repository_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.pull_requests
    ADD CONSTRAINT pull_requests_repository_id_fkey FOREIGN KEY (repository_id) REFERENCES public.repositories(id) ON DELETE CASCADE;


--
-- Name: push_subscriptions push_subscriptions_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.push_subscriptions
    ADD CONSTRAINT push_subscriptions_user_id_fkey FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;


--
-- Name: quota_batch_settlements quota_batch_settlements_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.quota_batch_settlements
    ADD CONSTRAINT quota_batch_settlements_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: quota_batch_settlements quota_batch_settlements_plan_code_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.quota_batch_settlements
    ADD CONSTRAINT quota_batch_settlements_plan_code_fkey FOREIGN KEY (plan_code) REFERENCES public.plan_catalog(plan_code);


--
-- Name: quota_batch_settlements quota_batch_settlements_review_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.quota_batch_settlements
    ADD CONSTRAINT quota_batch_settlements_review_id_fkey FOREIGN KEY (review_id) REFERENCES public.reviews(id) ON DELETE SET NULL;


--
-- Name: quota_operation_aggregates quota_operation_aggregates_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.quota_operation_aggregates
    ADD CONSTRAINT quota_operation_aggregates_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: quota_operation_aggregates quota_operation_aggregates_plan_code_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.quota_operation_aggregates
    ADD CONSTRAINT quota_operation_aggregates_plan_code_fkey FOREIGN KEY (plan_code) REFERENCES public.plan_catalog(plan_code);


--
-- Name: quota_operation_aggregates quota_operation_aggregates_review_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.quota_operation_aggregates
    ADD CONSTRAINT quota_operation_aggregates_review_id_fkey FOREIGN KEY (review_id) REFERENCES public.reviews(id) ON DELETE SET NULL;


--
-- Name: quota_policy_catalog quota_policy_catalog_plan_code_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.quota_policy_catalog
    ADD CONSTRAINT quota_policy_catalog_plan_code_fkey FOREIGN KEY (plan_code) REFERENCES public.plan_catalog(plan_code) ON DELETE CASCADE;


--
-- Name: recent_activity recent_activity_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.recent_activity
    ADD CONSTRAINT recent_activity_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: recent_activity recent_activity_review_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.recent_activity
    ADD CONSTRAINT recent_activity_review_id_fkey FOREIGN KEY (review_id) REFERENCES public.reviews(id) ON DELETE SET NULL;


--
-- Name: repo_security_standards repo_security_standards_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.repo_security_standards
    ADD CONSTRAINT repo_security_standards_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: repo_security_standards repo_security_standards_repository_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.repo_security_standards
    ADD CONSTRAINT repo_security_standards_repository_id_fkey FOREIGN KEY (repository_id) REFERENCES public.repositories(id);


--
-- Name: repo_security_standards repo_security_standards_standard_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.repo_security_standards
    ADD CONSTRAINT repo_security_standards_standard_id_fkey FOREIGN KEY (standard_id) REFERENCES public.security_standards(id) ON DELETE CASCADE;


--
-- Name: repositories repositories_connector_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.repositories
    ADD CONSTRAINT repositories_connector_id_fkey FOREIGN KEY (connector_id) REFERENCES public.integration_tokens(id) ON DELETE CASCADE;


--
-- Name: repositories repositories_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.repositories
    ADD CONSTRAINT repositories_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: repository_relations repository_relations_created_by_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.repository_relations
    ADD CONSTRAINT repository_relations_created_by_fkey FOREIGN KEY (created_by) REFERENCES public.users(id) ON DELETE SET NULL;


--
-- Name: repository_relations repository_relations_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.repository_relations
    ADD CONSTRAINT repository_relations_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: repository_relations repository_relations_related_repository_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.repository_relations
    ADD CONSTRAINT repository_relations_related_repository_id_fkey FOREIGN KEY (related_repository_id) REFERENCES public.repositories(id) ON DELETE CASCADE;


--
-- Name: repository_relations repository_relations_repository_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.repository_relations
    ADD CONSTRAINT repository_relations_repository_id_fkey FOREIGN KEY (repository_id) REFERENCES public.repositories(id) ON DELETE CASCADE;


--
-- Name: review_commits review_commits_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_commits
    ADD CONSTRAINT review_commits_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: review_commits review_commits_repository_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_commits
    ADD CONSTRAINT review_commits_repository_id_fkey FOREIGN KEY (repository_id) REFERENCES public.repositories(id) ON DELETE SET NULL;


--
-- Name: review_commits review_commits_review_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_commits
    ADD CONSTRAINT review_commits_review_id_fkey FOREIGN KEY (review_id) REFERENCES public.reviews(id) ON DELETE CASCADE;


--
-- Name: review_events review_events_review_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_events
    ADD CONSTRAINT review_events_review_id_fkey FOREIGN KEY (review_id) REFERENCES public.reviews(id) ON DELETE CASCADE;


--
-- Name: review_feedback review_feedback_ai_comment_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_feedback
    ADD CONSTRAINT review_feedback_ai_comment_id_fkey FOREIGN KEY (ai_comment_id) REFERENCES public.ai_comments(id) ON DELETE SET NULL;


--
-- Name: review_feedback review_feedback_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_feedback
    ADD CONSTRAINT review_feedback_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: review_feedback review_feedback_review_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_feedback
    ADD CONSTRAINT review_feedback_review_id_fkey FOREIGN KEY (review_id) REFERENCES public.reviews(id) ON DELETE SET NULL;


--
-- Name: review_outcomes review_outcomes_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_outcomes
    ADD CONSTRAINT review_outcomes_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: review_outcomes review_outcomes_review_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_outcomes
    ADD CONSTRAINT review_outcomes_review_id_fkey FOREIGN KEY (review_id) REFERENCES public.reviews(id);


--
-- Name: review_policy_log review_policy_log_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_policy_log
    ADD CONSTRAINT review_policy_log_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: review_policy_log review_policy_log_review_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_policy_log
    ADD CONSTRAINT review_policy_log_review_id_fkey FOREIGN KEY (review_id) REFERENCES public.reviews(id);


--
-- Name: review_policy_overrides review_policy_overrides_actor_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_policy_overrides
    ADD CONSTRAINT review_policy_overrides_actor_user_id_fkey FOREIGN KEY (actor_user_id) REFERENCES public.users(id);


--
-- Name: review_policy_overrides review_policy_overrides_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_policy_overrides
    ADD CONSTRAINT review_policy_overrides_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: review_policy_overrides review_policy_overrides_review_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_policy_overrides
    ADD CONSTRAINT review_policy_overrides_review_id_fkey FOREIGN KEY (review_id) REFERENCES public.reviews(id);


--
-- Name: review_security_findings review_security_findings_control_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_security_findings
    ADD CONSTRAINT review_security_findings_control_id_fkey FOREIGN KEY (control_id) REFERENCES public.security_controls(id);


--
-- Name: review_security_findings review_security_findings_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_security_findings
    ADD CONSTRAINT review_security_findings_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: review_security_findings review_security_findings_review_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_security_findings
    ADD CONSTRAINT review_security_findings_review_id_fkey FOREIGN KEY (review_id) REFERENCES public.reviews(id);


--
-- Name: review_security_findings review_security_findings_standard_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_security_findings
    ADD CONSTRAINT review_security_findings_standard_id_fkey FOREIGN KEY (standard_id) REFERENCES public.security_standards(id);


--
-- Name: review_share_links review_share_links_created_by_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_share_links
    ADD CONSTRAINT review_share_links_created_by_user_id_fkey FOREIGN KEY (created_by_user_id) REFERENCES public.users(id) ON DELETE CASCADE;


--
-- Name: review_share_links review_share_links_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_share_links
    ADD CONSTRAINT review_share_links_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: review_share_links review_share_links_review_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_share_links
    ADD CONSTRAINT review_share_links_review_id_fkey FOREIGN KEY (review_id) REFERENCES public.reviews(id) ON DELETE CASCADE;


--
-- Name: review_share_links review_share_links_revoked_by_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.review_share_links
    ADD CONSTRAINT review_share_links_revoked_by_user_id_fkey FOREIGN KEY (revoked_by_user_id) REFERENCES public.users(id) ON DELETE SET NULL;


--
-- Name: reviews reviews_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.reviews
    ADD CONSTRAINT reviews_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: reviews reviews_pull_request_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.reviews
    ADD CONSTRAINT reviews_pull_request_id_fkey FOREIGN KEY (pull_request_id) REFERENCES public.pull_requests(id) ON DELETE SET NULL;


--
-- Name: risk_factor_overrides risk_factor_overrides_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.risk_factor_overrides
    ADD CONSTRAINT risk_factor_overrides_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: risk_feature_snapshots risk_feature_snapshots_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.risk_feature_snapshots
    ADD CONSTRAINT risk_feature_snapshots_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: risk_feature_snapshots risk_feature_snapshots_review_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.risk_feature_snapshots
    ADD CONSTRAINT risk_feature_snapshots_review_id_fkey FOREIGN KEY (review_id) REFERENCES public.reviews(id);


--
-- Name: risk_model_versions risk_model_versions_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.risk_model_versions
    ADD CONSTRAINT risk_model_versions_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: river_client_queue river_client_queue_river_client_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.river_client_queue
    ADD CONSTRAINT river_client_queue_river_client_id_fkey FOREIGN KEY (river_client_id) REFERENCES public.river_client(id) ON DELETE CASCADE;


--
-- Name: scan_certificates scan_certificates_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.scan_certificates
    ADD CONSTRAINT scan_certificates_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: scan_certificates scan_certificates_review_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.scan_certificates
    ADD CONSTRAINT scan_certificates_review_id_fkey FOREIGN KEY (review_id) REFERENCES public.reviews(id);


--
-- Name: scheduled_review_configs scheduled_review_configs_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.scheduled_review_configs
    ADD CONSTRAINT scheduled_review_configs_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: scheduled_review_configs scheduled_review_configs_repository_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.scheduled_review_configs
    ADD CONSTRAINT scheduled_review_configs_repository_id_fkey FOREIGN KEY (repository_id) REFERENCES public.repositories(id) ON DELETE CASCADE;


--
-- Name: scheduled_review_runs scheduled_review_runs_config_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.scheduled_review_runs
    ADD CONSTRAINT scheduled_review_runs_config_id_fkey FOREIGN KEY (config_id) REFERENCES public.scheduled_review_configs(id) ON DELETE CASCADE;


--
-- Name: scheduled_review_runs scheduled_review_runs_review_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.scheduled_review_runs
    ADD CONSTRAINT scheduled_review_runs_review_id_fkey FOREIGN KEY (review_id) REFERENCES public.reviews(id) ON DELETE SET NULL;


--
-- Name: scim_tokens scim_tokens_created_by_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.scim_tokens
    ADD CONSTRAINT scim_tokens_created_by_user_id_fkey FOREIGN KEY (created_by_user_id) REFERENCES public.users(id) ON DELETE SET NULL;


--
-- Name: scim_tokens scim_tokens_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.scim_tokens
    ADD CONSTRAINT scim_tokens_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: security_controls security_controls_standard_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.security_controls
    ADD CONSTRAINT security_controls_standard_id_fkey FOREIGN KEY (standard_id) REFERENCES public.security_standards(id) ON DELETE CASCADE;


--
-- Name: security_cwe_controls security_cwe_controls_control_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.security_cwe_controls
    ADD CONSTRAINT security_cwe_controls_control_id_fkey FOREIGN KEY (control_id) REFERENCES public.security_controls(id) ON DELETE CASCADE;


--
-- Name: security_finding_triage security_finding_triage_actor_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.security_finding_triage
    ADD CONSTRAINT security_finding_triage_actor_user_id_fkey FOREIGN KEY (actor_user_id) REFERENCES public.users(id);


--
-- Name: security_finding_triage security_finding_triage_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.security_finding_triage
    ADD CONSTRAINT security_finding_triage_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: security_finding_triage security_finding_triage_review_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.security_finding_triage
    ADD CONSTRAINT security_finding_triage_review_id_fkey FOREIGN KEY (review_id) REFERENCES public.reviews(id);


--
-- Name: sentry_file_signals sentry_file_signals_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.sentry_file_signals
    ADD CONSTRAINT sentry_file_signals_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: sentry_file_signals sentry_file_signals_repository_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.sentry_file_signals
    ADD CONSTRAINT sentry_file_signals_repository_id_fkey FOREIGN KEY (repository_id) REFERENCES public.repositories(id) ON DELETE CASCADE;


--
-- Name: sentry_project_links sentry_project_links_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.sentry_project_links
    ADD CONSTRAINT sentry_project_links_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: sentry_project_links sentry_project_links_repository_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.sentry_project_links
    ADD CONSTRAINT sentry_project_links_repository_id_fkey FOREIGN KEY (repository_id) REFERENCES public.repositories(id) ON DELETE CASCADE;


--
-- Name: sso_identities sso_identities_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.sso_identities
    ADD CONSTRAINT sso_identities_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: sso_identities sso_identities_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.sso_identities
    ADD CONSTRAINT sso_identities_user_id_fkey FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;


--
-- Name: subscription_payments subscription_payments_subscription_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.subscription_payments
    ADD CONSTRAINT subscription_payments_subscription_id_fkey FOREIGN KEY (subscription_id) REFERENCES public.subscriptions(id);


--
-- Name: subscriptions subscriptions_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.subscriptions
    ADD CONSTRAINT subscriptions_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: subscriptions subscriptions_owner_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.subscriptions
    ADD CONSTRAINT subscriptions_owner_user_id_fkey FOREIGN KEY (owner_user_id) REFERENCES public.users(id);


--
-- Name: trial_eligibility trial_eligibility_first_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.trial_eligibility
    ADD CONSTRAINT trial_eligibility_first_org_id_fkey FOREIGN KEY (first_org_id) REFERENCES public.orgs(id) ON DELETE SET NULL;


--
-- Name: trial_eligibility trial_eligibility_first_subscription_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.trial_eligibility
    ADD CONSTRAINT trial_eligibility_first_subscription_id_fkey FOREIGN KEY (first_subscription_id) REFERENCES public.subscriptions(id) ON DELETE SET NULL;


--
-- Name: trial_eligibility trial_eligibility_first_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.trial_eligibility
    ADD CONSTRAINT trial_eligibility_first_user_id_fkey FOREIGN KEY (first_user_id) REFERENCES public.users(id);


--
-- Name: trial_eligibility trial_eligibility_reserved_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.trial_eligibility
    ADD CONSTRAINT trial_eligibility_reserved_org_id_fkey FOREIGN KEY (reserved_org_id) REFERENCES public.orgs(id) ON DELETE SET NULL;


--
-- Name: trial_eligibility trial_eligibility_reserved_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.trial_eligibility
    ADD CONSTRAINT trial_eligibility_reserved_user_id_fkey FOREIGN KEY (reserved_user_id) REFERENCES public.users(id);


--
-- Name: upgrade_replacement_cutovers upgrade_replacement_cutovers_old_local_subscription_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.upgrade_replacement_cutovers
    ADD CONSTRAINT upgrade_replacement_cutovers_old_local_subscription_id_fkey FOREIGN KEY (old_local_subscription_id) REFERENCES public.subscriptions(id) ON DELETE RESTRICT;


--
-- Name: upgrade_replacement_cutovers upgrade_replacement_cutovers_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.upgrade_replacement_cutovers
    ADD CONSTRAINT upgrade_replacement_cutovers_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: upgrade_replacement_cutovers upgrade_replacement_cutovers_owner_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.upgrade_replacement_cutovers
    ADD CONSTRAINT upgrade_replacement_cutovers_owner_user_id_fkey FOREIGN KEY (owner_user_id) REFERENCES public.users(id) ON DELETE RESTRICT;


--
-- Name: upgrade_replacement_cutovers upgrade_replacement_cutovers_replacement_local_subscriptio_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.upgrade_replacement_cutovers
    ADD CONSTRAINT upgrade_replacement_cutovers_replacement_local_subscriptio_fkey FOREIGN KEY (replacement_local_subscription_id) REFERENCES public.subscriptions(id) ON DELETE SET NULL;


--
-- Name: upgrade_replacement_cutovers upgrade_replacement_cutovers_upgrade_request_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.upgrade_replacement_cutovers
    ADD CONSTRAINT upgrade_replacement_cutovers_upgrade_request_id_fkey FOREIGN KEY (upgrade_request_id) REFERENCES public.upgrade_requests(upgrade_request_id) ON DELETE CASCADE;


--
-- Name: upgrade_requests upgrade_requests_actor_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.upgrade_requests
    ADD CONSTRAINT upgrade_requests_actor_user_id_fkey FOREIGN KEY (actor_user_id) REFERENCES public.users(id);


--
-- Name: upgrade_requests upgrade_requests_local_subscription_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.upgrade_requests
    ADD CONSTRAINT upgrade_requests_local_subscription_id_fkey FOREIGN KEY (local_subscription_id) REFERENCES public.subscriptions(id);


--
-- Name: upgrade_requests upgrade_requests_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.upgrade_requests
    ADD CONSTRAINT upgrade_requests_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: user_identities user_identities_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.user_identities
    ADD CONSTRAINT user_identities_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: user_identities user_identities_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.user_identities
    ADD CONSTRAINT user_identities_user_id_fkey FOREIGN KEY (user_id) REFERENCES public.users(id);


--
-- Name: user_management_audit user_management_audit_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.user_management_audit
    ADD CONSTRAINT user_management_audit_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: user_management_audit user_management_audit_performed_by_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.user_management_audit
    ADD CONSTRAINT user_management_audit_performed_by_user_id_fkey FOREIGN KEY (performed_by_user_id) REFERENCES public.users(id) ON DELETE CASCADE;


--
-- Name: user_management_audit user_management_audit_target_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.user_management_audit
    ADD CONSTRAINT user_management_audit_target_user_id_fkey FOREIGN KEY (target_user_id) REFERENCES public.users(id) ON DELETE CASCADE;


--
-- Name: user_notification_preferences user_notification_preferences_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.user_notification_preferences
    ADD CONSTRAINT user_notification_preferences_user_id_fkey FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;


--
-- Name: user_role_history user_role_history_changed_by_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.user_role_history
    ADD CONSTRAINT user_role_history_changed_by_user_id_fkey FOREIGN KEY (changed_by_user_id) REFERENCES public.users(id) ON DELETE CASCADE;


--
-- Name: user_role_history user_role_history_new_role_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.user_role_history
    ADD CONSTRAINT user_role_history_new_role_id_fkey FOREIGN KEY (new_role_id) REFERENCES public.roles(id) ON DELETE CASCADE;


--
-- Name: user_role_history user_role_history_old_role_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.user_role_history
    ADD CONSTRAINT user_role_history_old_role_id_fkey FOREIGN KEY (old_role_id) REFERENCES public.roles(id) ON DELETE SET NULL;


--
-- Name: user_role_history user_role_history_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.user_role_history
    ADD CONSTRAINT user_role_history_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE CASCADE;


--
-- Name: user_role_history user_role_history_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.user_role_history
    ADD CONSTRAINT user_role_history_user_id_fkey FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;


--
-- Name: user_roles user_roles_active_subscription_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.user_roles
    ADD CONSTRAINT user_roles_active_subscription_id_fkey FOREIGN KEY (active_subscription_id) REFERENCES public.subscriptions(id);


--
-- Name: user_roles user_roles_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.user_roles
    ADD CONSTRAINT user_roles_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- Name: user_roles user_roles_role_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.user_roles
    ADD CONSTRAINT user_roles_role_id_fkey FOREIGN KEY (role_id) REFERENCES public.roles(id);


--
-- Name: user_roles user_roles_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.user_roles
    ADD CONSTRAINT user_roles_user_id_fkey FOREIGN KEY (user_id) REFERENCES public.users(id);


--
-- Name: users users_created_by_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.users
    ADD CONSTRAINT users_created_by_user_id_fkey FOREIGN KEY (created_by_user_id) REFERENCES public.users(id) ON DELETE SET NULL;


--
-- Name: users users_deactivated_by_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.users
    ADD CONSTRAINT users_deactivated_by_user_id_fkey FOREIGN KEY (deactivated_by_user_id) REFERENCES public.users(id) ON DELETE SET NULL;


--
-- Name: users users_default_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.users
    ADD CONSTRAINT users_default_org_id_fkey FOREIGN KEY (default_org_id) REFERENCES public.orgs(id);


--
-- Name: webhook_registry webhook_registry_org_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.webhook_registry
    ADD CONSTRAINT webhook_registry_org_id_fkey FOREIGN KEY (org_id) REFERENCES public.orgs(id);


--
-- PostgreSQL database dump complete
--

\unrestrict dbmate


--
-- Dbmate schema migrations
--

INSERT INTO public.schema_migrations (version) VALUES
    ('20250719000001'),
    ('20250719000002'),
    ('20250719000003'),
    ('20250719000004'),
    ('20250720000001'),
    ('20250720000002'),
    ('20250720135317'),
    ('20250720182946'),
    ('20250721035816'),
    ('20250721141011'),
    ('20250722035359'),
    ('20250722040308'),
    ('20250722064012'),
    ('20250723093453'),
    ('20250728092945'),
    ('20250728093051'),
    ('20250731131105'),
    ('20250801150601'),
    ('20250805104629'),
    ('20250811091248'),
    ('20250811145541'),
    ('20250811145851'),
    ('20250815000001'),
    ('20250827180852'),
    ('20250827180901'),
    ('20250828094624'),
    ('20250828105719'),
    ('20250828112835'),
    ('20250828112941'),
    ('20250828113024'),
    ('20250905120000'),
    ('20250909120000'),
    ('20250924122125'),
    ('20250925120001'),
    ('20251007'),
    ('20251204105958'),
    ('20251204134413'),
    ('20251209'),
    ('20251213101233'),
    ('20251213103152'),
    ('20251213144431'),
    ('20251219135906'),
    ('20251222074428'),
    ('20251224132642'),
    ('20260120122547'),
    ('20260327100000'),
    ('20260327100100'),
    ('20260327100200'),
    ('20260327100300'),
    ('20260328121000'),
    ('20260328150000'),
    ('20260328151000'),
    ('20260330120000'),
    ('20260401153000'),
    ('20260401195429'),
    ('20260401204800'),
    ('20260403123000'),
    ('20260403124500'),
    ('20260403130000'),
    ('20260403151832'),
    ('20260411170000'),
    ('20260419193000'),
    ('20260420140334'),
    ('20260521120000'),
    ('20260521140000'),
    ('20260522120000'),
    ('20260527120000'),
    ('20260611185900'),
    ('20260612152523'),
    ('20260620000000'),
    ('20260621194000'),
    ('20260622180000'),
    ('20260623135113'),
    ('20260701120000'),
    ('20260702130000'),
    ('20260702140000'),
    ('20260702141000'),
    ('20260704150001'),
    ('20260706205257'),
    ('20260707220001'),
    ('20260709120000'),
    ('20260727120000'),
    ('20260727120001'),
    ('20260729150001'),
    ('20260803154217'),
    ('20260808000000'),
    ('20260808120000'),
    ('20260809120000'),
    ('20260809150000'),
    ('20260811120000'),
    ('20260813000000'),
    ('20260817120000'),
    ('20260817130000'),
    ('20260820141616'),
    ('20260821120000'),
    ('20260823120000'),
    ('20260823200000'),
    ('20260824190000'),
    ('20260825140000'),
    ('20260825190000'),
    ('20260905000000'),
    ('20260905010000'),
    ('20260905020000'),
    ('20260905030000'),
    ('20260905090000'),
    ('20261012090000'),
    ('20261012100000'),
    ('20261013090000'),
    ('20261017090000'),
    ('20261017100000'),
    ('20261020090000'),
    ('20261022120000'),
    ('20261022130000'),
    ('20261023090000'),
    ('20261025120000'),
    ('20261025120100'),
    ('20261025130000'),
    ('20261029104047'),
    ('20261029120000'),
    ('20261029134500'),
    ('20261029150000'),
    ('20261029150100'),
    ('20261029150200'),
    ('20261030134721'),
    ('20261031070300'),
    ('20261031120000'),
    ('20261031140000'),
    ('20261106135226'),
    ('20261120090000'),
    ('20261128120000'),
    ('20261128130000'),
    ('20261128130100'),
    ('20261129120000'),
    ('20261129150000'),
    ('20261130130000'),
    ('20261202070000'),
    ('20261205120000'),
    ('20261205120100'),
    ('20261205120200'),
    ('20261205130000'),
    ('20261209100000'),
    ('20261209110000'),
    ('20261213100000'),
    ('20261213110000');
