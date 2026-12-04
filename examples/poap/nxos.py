#!/usr/bin/env python
# SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
# SPDX-License-Identifier: Apache-2.0
#
# NX-OS POAP script for network-operator provisioning.
#
# Designed to run as a Cisco NX-OS POAP boot script. It contacts the
# network-operator HTTP provisioning API, applies the returned configuration
# (hostname, user accounts), optionally downloads a firmware image, and
# reports progress back so the operator can advance the device phase.
#
# API contract (network-operator internal/provisioning/http.go):
#
#   GET  /provisioning/config?serial=<SERIAL>
#        → { provisioningToken, image{url,checksum,checksumType}, userAccounts[{username,hashedPassword,hashAlgorithm}], hostname }
#
#   PUT  /provisioning/status-report?serial=<SERIAL>
#        Authorization: Bearer <provisioningToken>
#        Body: { status: <ProvisioningPhase>, detail: <string> }
#
# Valid status values and their effect on the device phase:
#   DataRetrieved               → informational
#   ScriptExecutionStarted      → informational
#   DownloadingImage            → informational
#   UpgradeStarting             → informational
#   InstallingCertificates      → informational
#   ExecutionFinishedWithoutReboot → SUCCESS (device → Provisioned)
#   RebootingDevice             → SUCCESS (device → Provisioned, reboot timer starts)
#   ScriptExecutionFailed       → FAILURE (device → Failed)
#   ImageDownloadFailed         → FAILURE (device → Failed)
#   UpgradeFailed               → FAILURE (device → Failed)
#
# Usage (set via POAP environment or override at the top of the file):
#   OPERATOR_URL  - base URL of the network-operator provisioning HTTP server
#                   e.g. http://192.168.1.1:8080
#   SKIP_IMAGE    - set to "true" to skip firmware download/install (testing)

import json
import os
import re
import subprocess
import sys
import time
import urllib2  # NX-OS ships Python 2.7

# ---------------------------------------------------------------------------
# Configuration — override via environment variables or edit directly
# ---------------------------------------------------------------------------

OPERATOR_URL = os.environ.get("OPERATOR_URL", "http://192.168.1.1:8080")
SKIP_IMAGE = os.environ.get("SKIP_IMAGE", "false").lower() == "true"

# How long to wait (seconds) between retries when the operator is unreachable
RETRY_INTERVAL = 10
MAX_RETRIES = 30

# ---------------------------------------------------------------------------
# Logging — all output goes to the POAP console (bootflash:/poap.log)
# ---------------------------------------------------------------------------

def log(msg):
    ts = time.strftime("%Y-%m-%dT%H:%M:%S")
    line = "[POAP] {}: {}".format(ts, msg)
    print(line)
    sys.stdout.flush()


def log_section(title):
    log("=" * 60)
    log(title)
    log("=" * 60)


# ---------------------------------------------------------------------------
# Serial number discovery
# ---------------------------------------------------------------------------

def get_serial():
    """Return the chassis serial number via NX-OS CLI."""
    log("Discovering serial number")
    try:
        out = cli("show version | json")
        data = json.loads(out)
        serial = data.get("chassis_id", "").strip()
        if not serial:
            # Fallback: parse text output
            out = cli("show version")
            for line in out.splitlines():
                if "Processor Board ID" in line:
                    serial = line.split()[-1].strip()
                    break
        if serial:
            log("Serial number: {}".format(serial))
            return serial.lower()
    except Exception as e:
        log("ERROR: failed to get serial number: {}".format(e))
    return None


# ---------------------------------------------------------------------------
# HTTP helpers
# ---------------------------------------------------------------------------

def http_get(url, token=None):
    req = urllib2.Request(url)
    if token:
        req.add_header("Authorization", "Bearer {}".format(token))
    resp = urllib2.urlopen(req, timeout=30)
    return resp.read()


def http_put(url, body, token):
    data = json.dumps(body)
    req = urllib2.Request(url, data=data)
    req.add_header("Content-Type", "application/json")
    req.add_header("Authorization", "Bearer {}".format(token))
    req.get_method = lambda: "PUT"
    try:
        resp = urllib2.urlopen(req, timeout=30)
        return resp.getcode()
    except urllib2.HTTPError as e:
        return e.code


# ---------------------------------------------------------------------------
# Status reporting
# ---------------------------------------------------------------------------

def report_status(serial, token, status, detail=""):
    url = "{}/provisioning/status-report?serial={}".format(OPERATOR_URL, serial)
    log("Reporting status: {} — {}".format(status, detail or "(no detail)"))
    code = http_put(url, {"status": status, "detail": detail}, token)
    if code not in (200, 201):
        log("WARNING: status report returned HTTP {}".format(code))
    else:
        log("Status reported OK (HTTP {})".format(code))


# ---------------------------------------------------------------------------
# Provisioning config retrieval
# ---------------------------------------------------------------------------

def fetch_provisioning_config(serial):
    url = "{}/provisioning/config?serial={}".format(OPERATOR_URL, serial)
    log("Fetching provisioning config from: {}".format(url))

    for attempt in range(1, MAX_RETRIES + 1):
        try:
            raw = http_get(url)
            config = json.loads(raw)
            log("Provisioning config received:")
            log("  hostname       : {}".format(config.get("hostname", "(not set)")))
            log("  image url      : {}".format(config.get("image", {}).get("url", "(none)")))
            log("  image checksum : {} ({})".format(
                config.get("image", {}).get("checksum", "(none)"),
                config.get("image", {}).get("checksumType", ""),
            ))
            log("  user accounts  : {}".format(
                ", ".join(u["username"] for u in config.get("userAccounts", []))
            ))
            log("  token          : {}...".format(config.get("provisioningToken", "")[:8]))
            return config
        except Exception as e:
            log("Attempt {}/{}: operator not reachable: {}".format(attempt, MAX_RETRIES, e))
            if attempt < MAX_RETRIES:
                log("Retrying in {} seconds".format(RETRY_INTERVAL))
                time.sleep(RETRY_INTERVAL)

    return None


# ---------------------------------------------------------------------------
# NX-OS configuration
# ---------------------------------------------------------------------------

def apply_hostname(hostname):
    log("Setting hostname: {}".format(hostname))
    try:
        cli("configure terminal ; hostname {} ; end".format(hostname))
        log("Hostname applied")
    except Exception as e:
        log("ERROR: failed to set hostname: {}".format(e))
        raise


def apply_user_accounts(user_accounts):
    for ua in user_accounts:
        username = ua.get("username", "")
        hashed = ua.get("hashedPassword", "")
        algo = ua.get("hashAlgorithm", "")
        log("Configuring user: {} (hash algorithm: {})".format(username, algo))
        try:
            if algo.upper() == "SCRYPT":
                # NX-OS accepts pre-hashed passwords with the $v3$ prefix
                cli("configure terminal ; username {} password {} role network-admin ; end".format(
                    username, hashed))
            elif algo.upper() in ("SHA512", "MD5"):
                cli("configure terminal ; username {} password {} role network-admin ; end".format(
                    username, hashed))
            else:
                log("WARNING: unknown hash algorithm '{}', skipping user {}".format(algo, username))
                continue
            log("User {} configured".format(username))
        except Exception as e:
            log("ERROR: failed to configure user {}: {}".format(username, e))
            raise


# ---------------------------------------------------------------------------
# Image download and install
# ---------------------------------------------------------------------------

def download_and_install_image(serial, token, image_cfg):
    url = image_cfg.get("url", "")
    checksum = image_cfg.get("checksum", "")
    checksum_type = image_cfg.get("checksumType", "MD5").upper()

    if not url:
        log("No image URL provided — skipping firmware install")
        return False

    filename = url.split("/")[-1]
    dest = "bootflash:{}".format(filename)

    log_section("Firmware Download")
    log("Image URL      : {}".format(url))
    log("Destination    : {}".format(dest))
    log("Expected {} : {}".format(checksum_type, checksum))

    report_status(serial, token, "DownloadingImage",
                  "Downloading {} from {}".format(filename, url))

    log("Starting copy (this may take several minutes)")
    try:
        cli("copy {} {} vrf management".format(url, dest))
        log("Download complete")
    except Exception as e:
        log("ERROR: image download failed: {}".format(e))
        report_status(serial, token, "ImageDownloadFailed", str(e))
        return False

    if checksum:
        log("Verifying {} checksum".format(checksum_type))
        try:
            out = cli("show file {} {}sum".format(dest, checksum_type.lower()))
            # Output format: "<hash>  bootflash:filename"
            actual = out.strip().split()[0]
            if actual.lower() != checksum.lower():
                msg = "Checksum mismatch: expected {} got {}".format(checksum, actual)
                log("ERROR: {}".format(msg))
                report_status(serial, token, "ImageDownloadFailed", msg)
                return False
            log("Checksum OK: {}".format(actual))
        except Exception as e:
            log("WARNING: could not verify checksum: {}".format(e))

    log_section("Firmware Install")
    report_status(serial, token, "UpgradeStarting",
                  "Installing {}".format(filename))

    log("Setting boot variable")
    try:
        cli("configure terminal ; boot nxos {} ; end".format(dest))
        cli("copy running-config startup-config")
        log("Boot variable set and startup-config saved")
    except Exception as e:
        log("ERROR: failed to set boot variable: {}".format(e))
        report_status(serial, token, "UpgradeFailed", str(e))
        return False

    return True


# ---------------------------------------------------------------------------
# Main POAP flow
# ---------------------------------------------------------------------------

def main():
    log_section("network-operator POAP Script Starting")
    log("Operator URL : {}".format(OPERATOR_URL))
    log("Skip image   : {}".format(SKIP_IMAGE))

    # 1 — Discover serial number
    serial = get_serial()
    if not serial:
        log("FATAL: could not determine serial number — aborting")
        sys.exit(1)

    # 2 — Fetch provisioning config (token + image + user accounts + hostname)
    log_section("Fetching Provisioning Configuration")
    config = fetch_provisioning_config(serial)
    if not config:
        log("FATAL: could not reach network-operator after {} retries — aborting".format(MAX_RETRIES))
        sys.exit(1)

    token = config.get("provisioningToken", "")
    if not token:
        log("FATAL: provisioning config missing token — aborting")
        sys.exit(1)

    report_status(serial, token, "DataRetrieved", "Provisioning config fetched from operator")
    report_status(serial, token, "ScriptExecutionStarted", "POAP script execution started")

    # 3 — Apply hostname
    log_section("Applying Hostname")
    hostname = config.get("hostname", "")
    if hostname:
        apply_hostname(hostname)
    else:
        log("No hostname in provisioning config — skipping")

    # 4 — Apply user accounts
    log_section("Applying User Accounts")
    user_accounts = config.get("userAccounts", [])
    if user_accounts:
        try:
            apply_user_accounts(user_accounts)
        except Exception as e:
            report_status(serial, token, "ScriptExecutionFailed",
                          "Failed to apply user accounts: {}".format(e))
            sys.exit(1)
    else:
        log("No user accounts in provisioning config — skipping")

    # 5 — Firmware download and install
    image_cfg = config.get("image", {})
    needs_reboot = False

    if SKIP_IMAGE:
        log("SKIP_IMAGE=true — skipping firmware download and install")
    elif image_cfg.get("url"):
        ok = download_and_install_image(serial, token, image_cfg)
        if not ok:
            sys.exit(1)
        needs_reboot = True
    else:
        log("No image URL in provisioning config — skipping firmware install")

    # 6 — Save config and finish
    log_section("Saving Configuration")
    try:
        cli("copy running-config startup-config")
        log("Running config saved to startup-config")
    except Exception as e:
        log("WARNING: failed to save config: {}".format(e))

    # 7 — Report completion and optionally reboot
    if needs_reboot:
        log_section("Rebooting Device")
        report_status(serial, token, "RebootingDevice",
                      "Firmware installed — rebooting into new image")
        log("Initiating reload")
        try:
            cli("reload")
        except Exception as e:
            log("WARNING: reload command returned error (may be expected): {}".format(e))
    else:
        log_section("Provisioning Complete")
        report_status(serial, token, "ExecutionFinishedWithoutReboot",
                      "POAP provisioning complete — no reboot required")
        log("POAP complete — device is now managed by network-operator")


# NX-OS POAP executes the script in a context where `cli` is a built-in.
# When running outside NX-OS (e.g. for local testing), we stub it out.
try:
    cli  # noqa: F821 — injected by NX-OS POAP runtime
except NameError:
    def cli(cmd):
        print("[cli stub] {}".format(cmd))
        return ""

main()
