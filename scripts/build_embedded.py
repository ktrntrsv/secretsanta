#!/usr/bin/env python3
"""Build private Linux bundles without putting credentials in linker arguments."""

import argparse
import getpass
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output-dir", type=Path, help="Parent directory for a new release folder")
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    os.umask(0o077)
    if shutil.which("go") is None:
        raise RuntimeError("Для сборки нужен установленный Go.")
    token = os.environ.get("TELEGRAM_BOT_TOKEN", "")
    if not token:
        if not sys.stdin.isatty():
            raise RuntimeError("Запусти скрипт в терминале для скрытого ввода токена.")
        token = getpass.getpass("Токен Telegram-бота (ввод скрыт): ")
    token = token.strip()
    if not re.fullmatch(r"[0-9]+:[A-Za-z0-9_-]+", token):
        raise RuntimeError("Неверный формат токена. Ожидается числовой ID, двоеточие и секретная часть.")

    # Do not use -ldflags -X: Go records linker flags in binary build metadata.
    # Source with the token, object cache and build scratch files stay in a private
    # temporary directory, removed on success, failure or Ctrl-C.
    with tempfile.TemporaryDirectory(prefix="secretsanta-build-") as temporary:
        work = Path(temporary)
        source = (root / "cmd/bot/token.go").read_text()
        marker = 'var embeddedToken = ""'
        if source.count(marker) != 1:
            raise RuntimeError("Изменился шаблон token.go; сборка остановлена.")
        replacement = work / "token.go"
        replacement.write_text(source.replace(marker, "var embeddedToken = " + json.dumps(token)))
        overlay = work / "overlay.json"
        overlay.write_text(json.dumps({"Replace": {str(root / "cmd/bot/token.go"): str(replacement)}}))
        env = os.environ.copy()
        env.pop("TELEGRAM_BOT_TOKEN", None)
        env.update(CGO_ENABLED="0", GOOS="linux", GOFLAGS="", GOCACHE=str(work / "cache"), GOTMPDIR=str(work / "tmp"))
        (work / "tmp").mkdir()
        archives = []
        for arch in ("amd64", "arm64"):
            print(f"Собираю Linux {arch}…", flush=True)
            bundle = work / f"secretsanta-linux-{arch}"
            bundle.mkdir()
            binary = bundle / "bot"
            env["GOARCH"] = arch
            result = subprocess.run(
                ["go", "build", "-trimpath", "-buildvcs=false", "-overlay", str(overlay),
                 "-ldflags=-s -w", "-o", str(binary), "./cmd/bot"],
                cwd=root, env=env, capture_output=True, text=True,
            )
            if result.returncode:
                details = (result.stdout + result.stderr).replace(token, "[REDACTED]")
                raise RuntimeError("Не удалось собрать бот:\n" + details)
            binary.chmod(0o700)
            (bundle / "README.txt").write_text(
                f"Secret Santa — Linux {arch}\n\n"
                "Этот бинарник содержит токен. Передавайте архив только владельцу сервера.\n"
                "Go и Docker для запуска не нужны. Нужны Linux, доступ к Telegram по HTTPS\n"
                "и установленные корневые сертификаты (пакет ca-certificates).\n\n"
                "1. uname -m: x86_64 = amd64; aarch64 = arm64.\n"
                "2. Распакуйте подходящий архив в постоянный каталог.\n"
                "3. Перейдите в этот каталог и выполните: chmod +x bot && ./bot\n"
                "Токен уже встроен. TELEGRAM_BOT_TOKEN в окружении, если задан, имеет приоритет.\n"
                "Процесс работает в терминале; для постоянного запуска настройте systemd\n"
                "или другой менеджер процессов с этим же рабочим каталогом.\n\n"
                "Бот создаёт data/game.json относительно рабочего каталога.\n"
                "При обновлении остановите старый процесс, сохраните резервную копию data/,\n"
                "замените только bot и запустите его из прежнего каталога.\n"
                "Не запускайте два экземпляра с одним токеном или каталогом data/.\n"
                "Для переноса существующей игры остановите прежний бот и отдельно перенесите\n"
                "его data/ в рабочий каталог до первого запуска. Архив данных игры не содержит.\n"
                "Организатор игры: @ktrntrsv.\n",
                encoding="utf-8",
            )
            archive = work / f"{bundle.name}.tar.gz"
            with tarfile.open(archive, "w:gz") as tar:
                tar.add(bundle, arcname=bundle.name)
            archives.append(archive)
        destination = (args.output_dir or root / "dist").resolve()
        destination.mkdir(parents=True, exist_ok=True)
        release = Path(tempfile.mkdtemp(prefix="secretsanta-private-", dir=destination))
        checksums = []
        for archive in archives:
            target = release / archive.name
            shutil.copyfile(archive, target)
            checksums.append(f"{hashlib.sha256(target.read_bytes()).hexdigest()}  {target.name}\n")
        (release / "SHA256SUMS").write_text("".join(checksums))
        print(f"Готово. Архивы со встроенным токеном: {release}")


if __name__ == "__main__":
    try:
        main()
    except KeyboardInterrupt:
        sys.exit("Сборка отменена.")
    except (RuntimeError, OSError) as error:
        sys.exit(str(error))
