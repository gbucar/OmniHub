-- Reject invalid usernames at the canonical participant creation API boundary.
-- Keep this as a forward migration so existing databases and rows are unaffected.
CREATE OR REPLACE FUNCTION api.add_participant (IN username text, IN password text, IN properties jsonb)
	RETURNS void
	LANGUAGE plpgsql
	VOLATILE
	CALLED ON NULL INPUT
	SECURITY INVOKER
	PARALLEL UNSAFE
	COST 1
	AS
$function$
DECLARE
	_user_id uuid;
BEGIN
	IF username IS NULL OR username !~ '[^[:space:]]' THEN
		RAISE EXCEPTION USING
			ERRCODE = '22023',
			MESSAGE = 'username must not be blank';
	END IF;

	INSERT INTO auth.users (username, password, role)
	VALUES (add_participant.username, add_participant.password, 'webuser')
	RETURNING auth.users.id INTO _user_id;

	INSERT INTO data.participants (user_id, properties)
	VALUES (_user_id, add_participant.properties);
END;
$function$;
