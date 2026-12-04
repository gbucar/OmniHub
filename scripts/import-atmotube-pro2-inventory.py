#!/usr/bin/env python3
"""Refresh the PRO 2 fresh-init SQL seed; does not connect to a database."""

import errno
import http.client
import json
import os
from pathlib import Path
import re
import signal
import socket
import ssl
import stat
import sys
from tempfile import NamedTemporaryFile


ROOT = Path(__file__).resolve().parents[1]
SEED = ROOT / "src/db/migrations/98_atmotubes.sql"
BEGIN = "    -- BEGIN GENERATED PRO 2 MACS\n"
END = "    -- END GENERATED PRO 2 MACS\n"
MAX_BODY = 8 * 1024 * 1024


class InventoryError(Exception):
    """An error whose message is safe to show to the operator."""


def load_api_key(path):
    try:
        text = path.read_text(encoding="utf-8-sig")
    except FileNotFoundError:
        raise InventoryError("missing repo-root .env.atmotube") from None
    except (OSError, UnicodeError):
        raise InventoryError("could not read repo-root .env.atmotube") from None

    values = re.findall(r"^[ \t]*(?:export[ \t]+)?API_KEY[ \t]*=(.*)$", text, re.M)
    if not values:
        raise InventoryError("API_KEY is missing from .env.atmotube")
    if len(values) != 1:
        raise InventoryError("API_KEY occurs more than once in .env.atmotube")
    # Accept a literal token, optionally quoted, without evaluating shell syntax.
    match = re.fullmatch(
        r"""[ \t]*(?:"([^"]*)"|'([^']*)'|([^ \t'"]*?))(?:[ \t]+#.*)?[ \t]*""", values[0]
    )
    if match is None:
        raise InventoryError("API_KEY is malformed in .env.atmotube")
    key = next(value for value in match.groups() if value is not None)
    if not key:
        raise InventoryError("API_KEY is empty in .env.atmotube")
    if not re.fullmatch(r"[!-~]+", key):
        raise InventoryError("API_KEY is malformed in .env.atmotube")
    return key


def deadline_expired(*_):
    raise TimeoutError


def fetch_devices(key):
    # Direct, verified TLS; no redirects, proxy lookup, or TLS session-key logging.
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    context.load_default_certs()
    connection = http.client.HTTPSConnection("api2.atmotube.com", timeout=10, context=context)
    handler = signal.signal(signal.SIGALRM, deadline_expired)
    signal.alarm(20)
    try:
        connection.request("GET", "/api/v1/devices", headers={
            "Accept": "application/json", "X-Api-Key": key,
        })
        with connection.getresponse() as response:
            if response.status != 200:
                raise InventoryError(f"inventory request returned HTTP {response.status}")
            length = response.length
            body = response.read(MAX_BODY + 1)
            if len(body) > MAX_BODY:
                raise InventoryError("inventory response exceeds the size limit")
            if length is not None and len(body) != length:
                raise InventoryError("inventory response was truncated")
    except TimeoutError:
        raise InventoryError("inventory HTTPS request timed out") from None
    except socket.gaierror:
        raise InventoryError("DNS lookup failed for api2.atmotube.com") from None
    except ssl.SSLCertVerificationError:
        raise InventoryError("TLS certificate verification failed for api2.atmotube.com") from None
    except ssl.SSLError:
        raise InventoryError("TLS connection failed for api2.atmotube.com") from None
    except OSError as error:
        code = errno.errorcode.get(error.errno, "unknown network error")
        raise InventoryError(f"inventory HTTPS request failed ({code})") from None
    except http.client.HTTPException:
        raise InventoryError("inventory server returned an invalid HTTP response") from None
    finally:
        signal.alarm(0)
        signal.signal(signal.SIGALRM, handler)
        connection.close()

    try:
        return json.loads(body)
    except (ValueError, RecursionError):
        raise InventoryError("inventory response is not valid JSON") from None


def normalize_mac(mac):
    if isinstance(mac, str):
        mac = mac.strip()
        if re.fullmatch(r"[0-9a-f]{12}|[0-9a-f]{2}([:-])(?:[0-9a-f]{2}\1){4}[0-9a-f]{2}", mac, re.I):
            return mac.replace(":", "").replace("-", "").lower()
    raise InventoryError("inventory or legacy seed contains an invalid MAC")


def render_seed(seed, devices):
    if not isinstance(devices, list) or not devices:
        raise InventoryError("inventory response must be a non-empty device list")
    macs = {normalize_mac(device.get("mac") if isinstance(device, dict) else None) for device in devices}
    if seed.count(BEGIN) != 1 or seed.count(END) != 1 or seed.index(BEGIN) > seed.index(END):
        raise InventoryError("migration is missing the expected PRO 2 seed markers")
    before, _, generated = seed.partition(BEGIN)
    _, _, after = generated.partition(END)
    legacy_rows = re.findall(r'''^\('[^']*', 'ATMOTUBE_PRO', NULL, '\{"atmotube_id": "([^"]*)"''', before, re.M)
    legacy = {normalize_mac(mac) for mac in legacy_rows}
    if len(legacy_rows) != 40 or len(legacy) != 40:
        raise InventoryError("migration does not contain 40 distinct original PRO MACs")
    if collisions := len(macs & legacy):
        raise InventoryError(f"{collisions} inventory MAC(s) collide with the original PRO seed")

    rows = ",\n".join(f"    '{mac}'" for mac in sorted(macs))
    return before + BEGIN + rows + "\n" + END + after, len(macs)


def refresh_seed(devices):
    try:
        original = SEED.read_bytes()
        seed, count = render_seed(original.decode("utf-8"), devices)
        updated = seed.encode("utf-8")
        if updated != original:
            mode = stat.S_IMODE(SEED.stat().st_mode)
            temp = NamedTemporaryFile(dir=SEED.parent, delete=False)
            try:
                with temp:
                    temp.write(updated)
                    os.fchmod(temp.fileno(), mode)
                if SEED.read_bytes() != original:
                    raise InventoryError("migration changed during generation; retry the refresh")
                os.replace(temp.name, SEED)
            finally:
                Path(temp.name).unlink(missing_ok=True)
        return count
    except (OSError, UnicodeError):
        raise InventoryError("could not refresh the migration file") from None


def main():
    try:
        if len(sys.argv) != 1:
            raise InventoryError("run this script without arguments")
        count = refresh_seed(fetch_devices(load_api_key(ROOT / ".env.atmotube")))
    except InventoryError as error:
        print(f"Import stopped: {error}", file=sys.stderr)
        return 1
    except KeyboardInterrupt:
        print("Import interrupted", file=sys.stderr)
        return 1
    except Exception:
        # Do not let unexpected exceptions print request or response data.
        print("Import stopped: unexpected error", file=sys.stderr)
        return 1
    print(f"PRO 2 seed count: {count}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
