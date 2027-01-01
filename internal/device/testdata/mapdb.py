#!/usr/bin/env python3
"""Build the SQLite fixtures the map.db reader is tested against.

Run from anywhere; it writes beside itself. The stores mirror the shape of
/data/ace/kvstorage/map.db on Fire OS 6: 1 KB pages, a deviceData table whose
root is an interior page, and two values long enough to spill into overflow
pages, one of them by less than the minimum local share so that SQLite keeps
the minimum on the page. Every value is invented.
"""

import base64
import pathlib
import sqlite3

from cryptography.hazmat.primitives.ciphers import Cipher, algorithms, modes

ACCESS_TOKEN = "Atna|" + ("fedcba9876543210" * 24)[:370]

ADP_TOKEN = "{enc:" + ("A" * 2600) + "}"
DEVICE_CERT = (
    "-----BEGIN CERTIFICATE-----\n" + ("Q" * 990) + "\n-----END CERTIFICATE-----\n"
)
HERE = pathlib.Path(__file__).resolve().parent
PRIVATE_KEY = (
    "-----BEGIN RSA PRIVATE KEY-----\n"
    + ("MIIEpAIBAAKCAQEA" * 160)
    + "\n-----END RSA PRIVATE KEY-----\n"
)
REFRESH_TOKEN = "Atnr|" + ("0123456789abcdef" * 22)[:348]

REGISTERED = {
    "access_token": ACCESS_TOKEN,
    "adp_token": ADP_TOKEN,
    "country_of_residence": "US",
    "device_cert": DEVICE_CERT,
    "device_private_key": PRIVATE_KEY,
    "preferred_marketplace": "ATVPDKIKX0DER",
    "refresh_token": REFRESH_TOKEN,
    "reg_app_name": "MYAPP",
    "reg_app_version": "0.1",
    "reg_country_code": "US",
    "reg_device_model": "EchoDevice",
    "reg_endpoint_type": "1",
    "reg_os_version": "1.1",
    "registration_state": "REGISTERED",
    "signature_algorithm": "SHA256WithRSA:1.0",
    "token_expire": "3528",
    "token_fetch_time": "36",
    "user_name": "Somebody",
}

UNREGISTERED = {
    "country_of_residence": "US",
    "preferred_marketplace": "ATVPDKIKX0DER",
    "registration_state": "UNREGISTERED",
}


def build(name: str, rows: dict[str, str], page_size: int, filler: int) -> None:
    path = HERE / name
    path.unlink(missing_ok=True)
    connection = sqlite3.connect(path)
    connection.execute(f"PRAGMA page_size = {page_size}")
    connection.execute(
        "CREATE TABLE deviceData (key TEXT PRIMARY KEY, value BLOB NOT NULL)"
    )
    for index in range(filler):
        connection.execute(
            "INSERT INTO deviceData VALUES (?, ?)",
            (f"filler_{index:03d}", f"filler value {index:03d} ".ljust(100, "-")),
        )
    for key, value in rows.items():
        connection.execute(
            "INSERT INTO deviceData VALUES (?, ?)", (key, value.encode())
        )
    connection.commit()
    connection.execute("VACUUM")
    connection.close()
    print(name, path.stat().st_size, "bytes")


def build_gateway(name: str, url: str) -> None:
    path = HERE / name
    path.unlink(missing_ok=True)
    connection = sqlite3.connect(path)
    connection.execute("PRAGMA page_size = 4096")
    connection.execute(
        "CREATE TABLE avsGatewayManager_verificationState"
        " (key TEXT PRIMARY KEY NOT NULL,value TEXT NOT NULL)"
    )
    connection.execute(
        "INSERT INTO avsGatewayManager_verificationState VALUES (?, ?)",
        ("state", f'{{"gatewayURL":"{url}","isVerified":true}}'),
    )
    connection.commit()
    connection.close()
    print(name, path.stat().st_size, "bytes")


def build_settings(name: str, start: str, end: str) -> None:
    path = HERE / name
    path.unlink(missing_ok=True)
    connection = sqlite3.connect(path)
    connection.execute("PRAGMA page_size = 4096")
    connection.execute(
        "CREATE TABLE deviceSettings (key TEXT PRIMARY KEY NOT NULL,"
        " value TEXT NOT NULL, status TEXT NOT NULL)"
    )
    for key, value in (
        ("SpeechRecognizer.wakeWords", '["ALEXA"]'),
        ("SpeechRecognizer::wakeWordConfirmation", f'"{start}"'),
        ("SpeechRecognizer::speechConfirmation", f'"{end}"'),
    ):
        connection.execute(
            "INSERT INTO deviceSettings VALUES (?, ?, 'SYNCHRONIZED')", (key, value)
        )
    connection.commit()
    connection.close()
    print(name, path.stat().st_size, "bytes")


def build_token_v2(name: str) -> None:
    """Build a map_data_storage_v2.db.

    The encryption key is AES-ECB+ wrapped (opaque to the test, which mocks the
    keystore unwrap) and the refresh token is AES-128-CBC encrypted under a
    fixed key and IV, as MAP stores it. An account that accounts does not list
    holds a token too, in an earlier row.
    """
    path = HERE / name
    path.unlink(missing_ok=True)
    key = bytes(range(16))
    iv = bytes(range(16, 32))
    token = "Atnr|" + ("0123456789abcdef" * 22)[:348]
    data = token.encode()
    pad = 16 - len(data) % 16
    data += bytes([pad]) * pad
    encryptor = Cipher(algorithms.AES(key), modes.CBC(iv)).encryptor()
    blob = iv + encryptor.update(data) + encryptor.finalize()
    encryptor = Cipher(algorithms.AES(key), modes.CBC(iv)).encryptor()
    stale = iv + encryptor.update(b"Atnr|stale" + bytes([6]) * 6) + encryptor.finalize()
    connection = sqlite3.connect(path)
    connection.execute("PRAGMA page_size = 4096")
    connection.execute(
        "CREATE TABLE encryption_data (_id INTEGER PRIMARY KEY AUTOINCREMENT,"
        "encryption_data_key TEXT NOT NULL,encryption_data_value TEXT NOT NULL)"
    )
    enc_insert = (
        "INSERT INTO encryption_data (encryption_data_key, encryption_data_value)"
        " VALUES (?, ?)"
    )
    connection.execute(
        enc_insert,
        (
            "key_encryption_secret",
            "AES-ECB+" + base64.b64encode(b"opaque-wrapped-key" * 14).decode(),
        ),
    )
    connection.execute(
        "CREATE TABLE account_data (_id INTEGER PRIMARY KEY AUTOINCREMENT,"
        "account_data_directed_id TEXT NOT NULL,account_data_key TEXT NOT NULL,"
        "account_data_value BLOB)"
    )
    account_insert = (
        "INSERT INTO account_data (account_data_directed_id, account_data_key,"
        " account_data_value) VALUES (?, ?, ?)"
    )
    connection.execute(
        "CREATE TABLE accounts (_id INTEGER PRIMARY KEY AUTOINCREMENT,"
        "directed_id TEXT UNIQUE NOT NULL,display_name TEXT NOT NULL)"
    )
    connection.execute(
        "INSERT INTO accounts (directed_id, display_name) VALUES (?, ?)",
        ("amzn1.account.TEST", "Somebody"),
    )
    connection.execute(
        account_insert,
        (
            "amzn1.account.OLD",
            "com.amazon.dcp.sso.token.oauth.amazon.refresh_token",
            stale,
        ),
    )
    for k in ("com.amazon.dcp.sso.property.account.pfm", "authDomain"):
        connection.execute(
            account_insert, ("amzn1.account.TEST", k, b"filler-encrypted-value")
        )
    connection.execute(
        account_insert,
        (
            "amzn1.account.TEST",
            "com.amazon.dcp.sso.token.oauth.amazon.refresh_token",
            blob,
        ),
    )
    connection.commit()
    connection.close()
    print(name, path.stat().st_size, "bytes; token len", len(token))


def main() -> None:
    build("registered.db", REGISTERED, 1024, 60)
    build("unregistered.db", UNREGISTERED, 1024, 60)
    build("default-pages.db", REGISTERED, 4096, 0)
    (HERE / "empty.db").write_bytes(b"")
    build_gateway("gateway-amazon.db", "https://bob-dispatch-prod-eu.amazon.com")
    build_gateway("gateway-relay.db", "https://127.0.0.1:8443")
    build_settings("settings-start.db", "TONE", "NONE")
    build_settings("settings-end.db", "NONE", "TONE")
    build_token_v2("token-v2.db")


if __name__ == "__main__":
    main()
