# Linux

Use when troubleshooting or automating tasks across Linux distributions (Debian, Ubuntu, Arch, Fedora, Kali, Parrot, openSUSE, Alpine).

Rules:
1. Never assume a single package manager, desktop environment, or init setup. Detect what is installed first (`cat /etc/os-release`, `command -v apt dnf pacman zypper apk`).
2. Read-only inspection first (`uname -a`, `ss -tulpn`, `systemctl status`, `journalctl -n 50`, `df -h`, `free -h`).
3. Before running `sudo` or modifying system configuration, explain the exact command and wait for user approval.
