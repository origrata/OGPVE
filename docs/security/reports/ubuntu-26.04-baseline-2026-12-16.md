# Laporan CVE Ubuntu 26.04 LTS (resolute) — scope OGPVE

- Digenerate: 2026-12-18T16:02:20.447266+00:00
- Feed OVAL CVE: 2026-12-17T11:49:10 | OVAL USN: 2026-12-17T11:43:29
- Semua resolute: 107667 CVE records (22621 unik, 2571 source pkg), 841 USN unik
- Scope OGPVE: 7792 CVE records (7614 unik), fixed=7383, unfixed/unknown=409, USN unik=78

| Source pkg | CVE fixed | CVE unfixed | USN records | USN terbaru |
|---|---:|---:|---:|---|
| apparmor | 0 | 0 | 0 |  |
| apt | 1 | 0 | 1 | USN-8996-1 |
| bridge-utils | 0 | 0 | 0 |  |
| ca-certificates | 0 | 0 | 4 | USN-9225-1, USN-9001-1, USN-8944-1 |
| cloud-utils | 0 | 0 | 0 |  |
| cpu-checker | 0 | 0 | 0 |  |
| curl | 51 | 11 | 7 | USN-8927-1, USN-8820-1, USN-8670-3 |
| dbus | 5 | 0 | 1 | USN-9728-1 |
| dpkg | 1 | 0 | 1 | USN-9815-1 |
| edk2 | 8 | 69 | 1 | USN-8865-1 |
| genisoimage | 0 | 0 | 0 |  |
| glibc | 25 | 5 | 4 | USN-9730-1, USN-9065-1, USN-8737-1 |
| gnupg | 0 | 0 | 0 |  |
| grub2 | 0 | 0 | 0 |  |
| gzip | 2 | 0 | 1 | USN-8512-1 |
| iproute2 | 0 | 0 | 0 |  |
| iptables | 0 | 0 | 0 |  |
| libvirt | 8 | 2 | 2 | USN-8831-1, USN-8652-1 |
| libvirt-hwe | 6 | 2 | 1 | USN-8833-1 |
| libzstd | 1 | 0 | 1 | USN-9627-1 |
| linux | 7098 | 0 | 12 | USN-9766-1, USN-9166-1, USN-9018-1 |
| linux-firmware | 0 | 44 | 0 |  |
| lvm2 | 0 | 2 | 0 |  |
| lxc | 1 | 1 | 1 | USN-8826-1 |
| lxc-templates | 0 | 1 | 0 |  |
| netplan.io | 0 | 0 | 0 |  |
| nfs-utils | 0 | 2 | 0 |  |
| open-iscsi | 7 | 4 | 1 | USN-9647-1 |
| openssh | 27 | 0 | 4 | USN-8928-1, USN-8721-1, USN-8533-1 |
| openssl | 69 | 6 | 7 | USN-9466-1, USN-8861-1, USN-8847-1 |
| perl | 17 | 6 | 5 | USN-9806-1, USN-9471-1, USN-9006-1 |
| polkit | 0 | 0 | 0 |  |
| python3.14 | 13 | 30 | 2 | USN-8744-1, USN-8509-1 |
| qemu | 0 | 103 | 0 |  |
| qemu-hwe | 0 | 103 | 0 |  |
| seabios | 0 | 0 | 0 |  |
| shim-signed | 0 | 1 | 0 |  |
| slirp | 1 | 0 | 1 | USN-9400-1 |
| socat | 1 | 0 | 1 | USN-8511-1 |
| sqlite3 | 15 | 3 | 4 | USN-9259-1, USN-8775-1, USN-8565-1 |
| sudo | 4 | 0 | 3 | USN-9804-1, USN-8895-1, USN-8803-1 |
| swtpm | 0 | 1 | 0 |  |
| systemd | 3 | 2 | 1 | USN-8626-1 |
| tar | 4 | 0 | 5 | USN-9755-1, USN-8510-1, USN-8477-3 |
| u-boot | 8 | 11 | 2 | USN-8930-1, USN-8884-1 |
| wget | 7 | 0 | 4 | USN-9811-1, USN-8572-1, USN-8543-2 |
| xz-utils | 0 | 0 | 1 | USN-8945-1 |

## Unfixed / unknown dalam scope

- **CVE-2026-111480** (medium) — `curl` — USN terkait: -
- **CVE-2026-111481** (medium) — `curl` — USN terkait: -
- **CVE-2026-111482** (medium) — `curl` — USN terkait: -
- **CVE-2026-111878** (medium) — `curl` — USN terkait: -
- **CVE-2026-111950** (medium) — `curl` — USN terkait: -
- **CVE-2026-111951** (medium) — `curl` — USN terkait: -
- **CVE-2026-111952** (medium) — `curl` — USN terkait: -
- **CVE-2026-111954** (medium) — `curl` — USN terkait: -
- **CVE-2026-124333** (medium) — `curl` — USN terkait: -
- **CVE-2026-124334** (medium) — `curl` — USN terkait: -
- **CVE-2026-125700** (medium) — `curl` — USN terkait: -
- **CVE-2024-13745** (medium) — `edk2` — USN terkait: -
- **CVE-2025-15467** (medium) — `edk2` — USN terkait: USN-7980-1
- **CVE-2025-66199** (low) — `edk2` — USN terkait: USN-7980-1
- **CVE-2025-68160** (low) — `edk2` — USN terkait: USN-7980-1, USN-7980-2
- **CVE-2025-69418** (low) — `edk2` — USN terkait: USN-7980-1, USN-7980-2
- **CVE-2025-69419** (low) — `edk2` — USN terkait: USN-7980-1, USN-7980-2
- **CVE-2026-7383** (low) — `edk2` — USN terkait: USN-8414-2, USN-8414-1
- **CVE-2026-9076** (low) — `edk2` — USN terkait: USN-8414-2, USN-8414-1
- **CVE-2026-14456** (medium) — `edk2` — USN terkait: USN-8678-1
- **CVE-2026-14457** (low) — `edk2` — USN terkait: USN-8678-1
- **CVE-2026-14968** (medium) — `edk2` — USN terkait: -
- **CVE-2026-18448** (medium) — `edk2` — USN terkait: -
- **CVE-2026-18798** (medium) — `edk2` — USN terkait: USN-8678-1
- **CVE-2026-22796** (low) — `edk2` — USN terkait: USN-7980-1, USN-7980-2
- **CVE-2026-28387** (low) — `edk2` — USN terkait: USN-8155-1, USN-8155-2
- **CVE-2026-28388** (low) — `edk2` — USN terkait: USN-8155-1, USN-8155-2
- **CVE-2026-28389** (low) — `edk2` — USN terkait: USN-8155-1, USN-8155-2
- **CVE-2026-28390** (low) — `edk2` — USN terkait: USN-8155-1, USN-8155-2
- **CVE-2026-31789** (low) — `edk2` — USN terkait: USN-8155-1
- **CVE-2026-31790** (medium) — `edk2` — USN terkait: USN-8155-1
- **CVE-2026-34180** (low) — `edk2` — USN terkait: USN-8414-2, USN-8414-1
- **CVE-2026-34181** (low) — `edk2` — USN terkait: USN-8414-1
- **CVE-2026-34182** (medium) — `edk2` — USN terkait: USN-8414-2, USN-8414-1
- **CVE-2026-34183** (medium) — `edk2` — USN terkait: USN-8414-1
- **CVE-2026-35189** (low) — `edk2` — USN terkait: USN-8847-1, USN-8847-2
- **CVE-2026-35190** (medium) — `edk2` — USN terkait: -
- **CVE-2026-35191** (low) — `edk2` — USN terkait: USN-8847-1
- **CVE-2026-42764** (medium) — `edk2` — USN terkait: USN-8414-1
- **CVE-2026-42766** (low) — `edk2` — USN terkait: USN-8414-2, USN-8414-1
- **CVE-2026-42767** (low) — `edk2` — USN terkait: USN-8414-1
- **CVE-2026-42768** (low) — `edk2` — USN terkait: USN-8414-1
- **CVE-2026-42769** (low) — `edk2` — USN terkait: USN-8414-1
- **CVE-2026-42770** (low) — `edk2` — USN terkait: USN-8414-1
- **CVE-2026-42772** (low) — `edk2` — USN terkait: USN-8861-1
- **CVE-2026-45445** (medium) — `edk2` — USN terkait: USN-8414-1
- **CVE-2026-45446** (low) — `edk2` — USN terkait: USN-8414-1
- **CVE-2026-45447** (high) — `edk2` — USN terkait: USN-8414-2, USN-8414-1
- **CVE-2026-54872** (low) — `edk2` — USN terkait: USN-8847-1, USN-8847-2
- **CVE-2026-54873** (low) — `edk2` — USN terkait: USN-8861-1
- **CVE-2026-54875** (low) — `edk2` — USN terkait: USN-8847-1
- **CVE-2026-63073** (low) — `edk2` — USN terkait: USN-8678-1
- **CVE-2026-63074** (low) — `edk2` — USN terkait: USN-8678-1, USN-8678-2
- **CVE-2026-63075** (low) — `edk2` — USN terkait: USN-8678-1
- **CVE-2026-72897** (low) — `edk2` — USN terkait: USN-8847-1
- **CVE-2026-75804** (low) — `edk2` — USN terkait: USN-8847-1
- **CVE-2026-75805** (low) — `edk2` — USN terkait: USN-8847-1
- **CVE-2026-75806** (low) — `edk2` — USN terkait: USN-8847-1
- **CVE-2026-77696** (low) — `edk2` — USN terkait: USN-8847-1, USN-8847-2
- **CVE-2026-84782** (high) — `edk2` — USN terkait: USN-8847-1, USN-8847-2
- **CVE-2026-84784** (low) — `edk2` — USN terkait: USN-8847-1
- **CVE-2026-84785** (medium) — `edk2` — USN terkait: -
- **CVE-2026-84786** (medium) — `edk2` — USN terkait: USN-9466-1
- **CVE-2026-88822** (medium) — `edk2` — USN terkait: -
- **CVE-2026-88823** (medium) — `edk2` — USN terkait: USN-9466-1
- **CVE-2026-95690** (medium) — `edk2` — USN terkait: -
- **CVE-2026-95691** (medium) — `edk2` — USN terkait: USN-9466-1
- **CVE-2026-95692** (medium) — `edk2` — USN terkait: USN-9466-1
- **CVE-2026-97631** (medium) — `edk2` — USN terkait: -
- **CVE-2026-107493** (medium) — `edk2` — USN terkait: USN-9466-1
- **CVE-2026-107494** (medium) — `edk2` — USN terkait: USN-9466-1
- **CVE-2026-107496** (medium) — `edk2` — USN terkait: USN-9466-1
- **CVE-2026-120665** (medium) — `edk2` — USN terkait: -
- **CVE-2026-120666** (medium) — `edk2` — USN terkait: -
- **CVE-2026-120667** (medium) — `edk2` — USN terkait: -
- **CVE-2026-121481** (medium) — `edk2` — USN terkait: -
- **CVE-2026-121482** (medium) — `edk2` — USN terkait: USN-9466-1
- **CVE-2026-123780** (medium) — `edk2` — USN terkait: -
- **CVE-2026-124709** (medium) — `edk2` — USN terkait: USN-9466-1
- **CVE-2026-129306** (medium) — `edk2` — USN terkait: -
- **CVE-2026-121757** (medium) — `glibc` — USN terkait: -
- **CVE-2026-145112** (medium) — `glibc` — USN terkait: -
- **CVE-2026-146837** (medium) — `glibc` — USN terkait: -
- **CVE-2026-146838** (medium) — `glibc` — USN terkait: -
- **CVE-2026-148716** (medium) — `glibc` — USN terkait: -
- **CVE-2026-15268** (medium) — `libvirt` — USN terkait: -
- **CVE-2026-119151** (medium) — `libvirt` — USN terkait: -
- **CVE-2026-15268** (medium) — `libvirt-hwe` — USN terkait: -
- **CVE-2026-119151** (medium) — `libvirt-hwe` — USN terkait: -
- **CVE-2019-0154** (medium) — `linux-firmware` — USN terkait: USN-4183-1, USN-4184-1, USN-4185-1, USN-4186-1, USN-4186-2
- **CVE-2020-12313** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2020-12317** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2020-12319** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2021-0066** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2021-0072** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2021-0076** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2021-0161** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2021-0164** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2021-0165** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2021-0166** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2021-0168** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2021-0170** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2021-0172** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2021-0173** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2021-0174** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2021-0175** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2021-0176** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2021-0183** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2021-33110** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2021-33113** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2021-33114** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2021-33115** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2021-33139** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2021-33155** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2022-27635** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2022-28667** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2022-36351** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2022-37341** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2022-38076** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2022-40964** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2023-4969** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2023-25951** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2023-26586** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2023-28374** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2023-28720** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2023-31346** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2023-31347** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2023-32642** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2023-32644** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2023-32651** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2023-33875** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2023-34983** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2023-35061** (medium) — `linux-firmware` — USN terkait: -
- **CVE-2026-19617** (medium) — `lvm2` — USN terkait: -
- **CVE-2026-19617** (medium) — `lvm2` — USN terkait: -
- **CVE-2026-100395** (medium) — `lxc` — USN terkait: -
- **CVE-2017-18641** (medium) — `lxc-templates` — USN terkait: -
- **CVE-2026-89096** (medium) — `nfs-utils` — USN terkait: -
- **CVE-2026-89098** (medium) — `nfs-utils` — USN terkait: -
- **CVE-2026-55995** (medium) — `open-iscsi` — USN terkait: USN-8807-1
- **CVE-2026-115484** (medium) — `open-iscsi` — USN terkait: -
- **CVE-2026-115485** (medium) — `open-iscsi` — USN terkait: -
- **CVE-2026-115486** (medium) — `open-iscsi` — USN terkait: -
- **CVE-2026-35190** (medium) — `openssl` — USN terkait: -
- **CVE-2026-84785** (medium) — `openssl` — USN terkait: -
- **CVE-2026-88822** (medium) — `openssl` — USN terkait: -
- **CVE-2026-95690** (medium) — `openssl` — USN terkait: -
- **CVE-2026-120666** (medium) — `openssl` — USN terkait: -
- **CVE-2026-121481** (medium) — `openssl` — USN terkait: -
- **CVE-2026-139841** (medium) — `perl` — USN terkait: -
- **CVE-2026-139842** (medium) — `perl` — USN terkait: -
- **CVE-2026-139843** (medium) — `perl` — USN terkait: -
- **CVE-2026-139845** (medium) — `perl` — USN terkait: -
- **CVE-2026-151128** (medium) — `perl` — USN terkait: -
- **CVE-2026-151129** (medium) — `perl` — USN terkait: -
- **CVE-2025-12781** (medium) — `python3.14` — USN terkait: -
- **CVE-2026-0864** (medium) — `python3.14` — USN terkait: USN-9851-1
- **CVE-2026-6879** (medium) — `python3.14` — USN terkait: USN-9851-1
- **CVE-2026-7210** (medium) — `python3.14` — USN terkait: USN-9293-1, USN-9531-1
- **CVE-2026-11940** (medium) — `python3.14` — USN terkait: USN-9293-1, USN-9531-1
- **CVE-2026-11972** (medium) — `python3.14` — USN terkait: USN-9293-1, USN-9531-1
- **CVE-2026-12345** (medium) — `python3.14` — USN terkait: USN-9851-1
- **CVE-2026-15310** (medium) — `python3.14` — USN terkait: USN-9851-1
- **CVE-2026-15806** (medium) — `python3.14` — USN terkait: USN-9851-1
- **CVE-2026-16052** (medium) — `python3.14` — USN terkait: USN-9851-1
- **CVE-2026-17084** (medium) — `python3.14` — USN terkait: USN-9851-1
- **CVE-2026-18503** (medium) — `python3.14` — USN terkait: USN-9851-1
- **CVE-2026-19445** (medium) — `python3.14` — USN terkait: USN-9293-1, USN-9531-1
- **CVE-2026-19552** (medium) — `python3.14` — USN terkait: USN-9851-1
- **CVE-2026-19553** (medium) — `python3.14` — USN terkait: USN-9293-1, USN-9531-1
- **CVE-2026-19672** (medium) — `python3.14` — USN terkait: USN-9851-1
- **CVE-2026-82049** (medium) — `python3.14` — USN terkait: USN-9293-1, USN-9531-1
- **CVE-2026-87910** (medium) — `python3.14` — USN terkait: USN-9851-1
- **CVE-2026-103995** (medium) — `python3.14` — USN terkait: USN-9851-1
- **CVE-2026-114583** (medium) — `python3.14` — USN terkait: USN-9851-1
- **CVE-2026-115557** (medium) — `python3.14` — USN terkait: USN-9293-1, USN-9531-1
- **CVE-2026-115559** (medium) — `python3.14` — USN terkait: USN-9851-1
- **CVE-2026-115791** (medium) — `python3.14` — USN terkait: USN-9851-1
- **CVE-2026-116566** (medium) — `python3.14` — USN terkait: USN-9851-1
- **CVE-2026-118444** (medium) — `python3.14` — USN terkait: -
- **CVE-2026-118447** (medium) — `python3.14` — USN terkait: -
- **CVE-2026-118448** (medium) — `python3.14` — USN terkait: -
- **CVE-2026-119170** (medium) — `python3.14` — USN terkait: -
- **CVE-2026-124249** (medium) — `python3.14` — USN terkait: USN-9851-1
- **CVE-2026-147483** (medium) — `python3.14` — USN terkait: USN-9851-1
- **CVE-2019-12067** (low) — `qemu` — USN terkait: -
- **CVE-2020-13791** (low) — `qemu` — USN terkait: -
- **CVE-2020-25741** (low) — `qemu` — USN terkait: -
- **CVE-2020-25742** (low) — `qemu` — USN terkait: -
- **CVE-2020-25743** (low) — `qemu` — USN terkait: -
- **CVE-2020-35503** (low) — `qemu` — USN terkait: -
- **CVE-2021-3735** (low) — `qemu` — USN terkait: -
- **CVE-2021-20255** (medium) — `qemu` — USN terkait: -
- **CVE-2022-3872** (medium) — `qemu` — USN terkait: -
- **CVE-2023-1386** (low) — `qemu` — USN terkait: -
- **CVE-2024-6519** (medium) — `qemu` — USN terkait: USN-8161-1, USN-8412-1
- **CVE-2024-8612** (medium) — `qemu` — USN terkait: -
- **CVE-2026-2243** (medium) — `qemu` — USN terkait: USN-8161-1, USN-8412-1
- **CVE-2026-3195** (medium) — `qemu` — USN terkait: USN-8161-1
- **CVE-2026-3196** (medium) — `qemu` — USN terkait: USN-8161-1
- **CVE-2026-3842** (medium) — `qemu` — USN terkait: USN-8161-1
- **CVE-2026-3886** (high) — `qemu` — USN terkait: -
- **CVE-2026-3890** (medium) — `qemu` — USN terkait: -
- **CVE-2026-5744** (medium) — `qemu` — USN terkait: -
- **CVE-2026-5761** (medium) — `qemu` — USN terkait: -
- **CVE-2026-5763** (medium) — `qemu` — USN terkait: -
- **CVE-2026-6288** (medium) — `qemu` — USN terkait: -
- **CVE-2026-6425** (medium) — `qemu` — USN terkait: -
- **CVE-2026-6426** (medium) — `qemu` — USN terkait: -
- **CVE-2026-6502** (medium) — `qemu` — USN terkait: -
- **CVE-2026-7180** (medium) — `qemu` — USN terkait: -
- **CVE-2026-8341** (medium) — `qemu` — USN terkait: -
- **CVE-2026-8343** (medium) — `qemu` — USN terkait: -
- **CVE-2026-8348** (medium) — `qemu` — USN terkait: -
- **CVE-2026-9238** (medium) — `qemu` — USN terkait: -
- **CVE-2026-12080** (medium) — `qemu` — USN terkait: -
- **CVE-2026-15251** (medium) — `qemu` — USN terkait: -
- **CVE-2026-15264** (medium) — `qemu` — USN terkait: -
- **CVE-2026-15578** (medium) — `qemu` — USN terkait: -
- **CVE-2026-15705** (medium) — `qemu` — USN terkait: -
- **CVE-2026-16043** (medium) — `qemu` — USN terkait: -
- **CVE-2026-16271** (medium) — `qemu` — USN terkait: -
- **CVE-2026-16288** (medium) — `qemu` — USN terkait: -
- **CVE-2026-16457** (medium) — `qemu` — USN terkait: -
- **CVE-2026-17516** (medium) — `qemu` — USN terkait: -
- **CVE-2026-17588** (medium) — `qemu` — USN terkait: -
- **CVE-2026-18054** (medium) — `qemu` — USN terkait: -
- **CVE-2026-18204** (medium) — `qemu` — USN terkait: -
- **CVE-2026-18410** (medium) — `qemu` — USN terkait: -
- **CVE-2026-18609** (medium) — `qemu` — USN terkait: -
- **CVE-2026-41435** (medium) — `qemu` — USN terkait: -
- **CVE-2026-41436** (medium) — `qemu` — USN terkait: -
- **CVE-2026-41437** (medium) — `qemu` — USN terkait: -
- **CVE-2026-41438** (medium) — `qemu` — USN terkait: -
- **CVE-2026-41439** (medium) — `qemu` — USN terkait: -
- **CVE-2026-41440** (medium) — `qemu` — USN terkait: -
- **CVE-2026-48002** (medium) — `qemu` — USN terkait: -
- **CVE-2026-48003** (medium) — `qemu` — USN terkait: -
- **CVE-2026-48004** (medium) — `qemu` — USN terkait: -
- **CVE-2026-48914** (medium) — `qemu` — USN terkait: -
- **CVE-2026-48915** (medium) — `qemu` — USN terkait: -
- **CVE-2026-50624** (medium) — `qemu` — USN terkait: -
- **CVE-2026-50625** (medium) — `qemu` — USN terkait: -
- **CVE-2026-50626** (medium) — `qemu` — USN terkait: -
- **CVE-2026-58581** (medium) — `qemu` — USN terkait: -
- **CVE-2026-58582** (medium) — `qemu` — USN terkait: -
- **CVE-2026-61402** (medium) — `qemu` — USN terkait: -
- **CVE-2026-61404** (medium) — `qemu` — USN terkait: -
- **CVE-2026-61405** (medium) — `qemu` — USN terkait: -
- **CVE-2026-61406** (medium) — `qemu` — USN terkait: -
- **CVE-2026-61475** (medium) — `qemu` — USN terkait: -
- **CVE-2026-61476** (medium) — `qemu` — USN terkait: -
- **CVE-2026-63109** (medium) — `qemu` — USN terkait: -
- **CVE-2026-63110** (medium) — `qemu` — USN terkait: -
- **CVE-2026-63318** (medium) — `qemu` — USN terkait: -
- **CVE-2026-63319** (medium) — `qemu` — USN terkait: -
- **CVE-2026-63320** (medium) — `qemu` — USN terkait: -
- **CVE-2026-63321** (medium) — `qemu` — USN terkait: -
- **CVE-2026-63322** (medium) — `qemu` — USN terkait: -
- **CVE-2026-63323** (medium) — `qemu` — USN terkait: -
- **CVE-2026-63324** (medium) — `qemu` — USN terkait: -
- **CVE-2026-65928** (medium) — `qemu` — USN terkait: -
- **CVE-2026-65929** (medium) — `qemu` — USN terkait: -
- **CVE-2026-66019** (medium) — `qemu` — USN terkait: -
- **CVE-2026-66020** (medium) — `qemu` — USN terkait: -
- **CVE-2026-66021** (medium) — `qemu` — USN terkait: -
- **CVE-2026-66022** (medium) — `qemu` — USN terkait: -
- **CVE-2026-66899** (medium) — `qemu` — USN terkait: -
- **CVE-2026-66900** (medium) — `qemu` — USN terkait: -
- **CVE-2026-77913** (medium) — `qemu` — USN terkait: -
- **CVE-2026-81627** (medium) — `qemu` — USN terkait: -
- **CVE-2026-84788** (medium) — `qemu` — USN terkait: -
- **CVE-2026-93834** (medium) — `qemu` — USN terkait: -
- **CVE-2026-97889** (medium) — `qemu` — USN terkait: -
- **CVE-2026-101291** (medium) — `qemu` — USN terkait: -
- **CVE-2026-111819** (medium) — `qemu` — USN terkait: -
- **CVE-2026-118490** (medium) — `qemu` — USN terkait: -
- **CVE-2026-118594** (medium) — `qemu` — USN terkait: -
- **CVE-2026-124559** (medium) — `qemu` — USN terkait: -
- **CVE-2026-125683** (medium) — `qemu` — USN terkait: -
- **CVE-2026-126657** (medium) — `qemu` — USN terkait: -
- **CVE-2026-127233** (medium) — `qemu` — USN terkait: -
- **CVE-2026-128868** (medium) — `qemu` — USN terkait: -
- **CVE-2026-132127** (medium) — `qemu` — USN terkait: -
- **CVE-2026-135062** (medium) — `qemu` — USN terkait: -
- **CVE-2026-135813** (medium) — `qemu` — USN terkait: -
- **CVE-2026-142015** (medium) — `qemu` — USN terkait: -
- **CVE-2026-142127** (medium) — `qemu` — USN terkait: -
- **CVE-2019-12067** (low) — `qemu-hwe` — USN terkait: -
- **CVE-2020-13791** (low) — `qemu-hwe` — USN terkait: -
- **CVE-2020-25741** (low) — `qemu-hwe` — USN terkait: -
- **CVE-2020-25742** (low) — `qemu-hwe` — USN terkait: -
- **CVE-2020-25743** (low) — `qemu-hwe` — USN terkait: -
- **CVE-2020-35503** (low) — `qemu-hwe` — USN terkait: -
- **CVE-2021-3735** (low) — `qemu-hwe` — USN terkait: -
- **CVE-2021-20255** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2022-3872** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2023-1386** (low) — `qemu-hwe` — USN terkait: -
- **CVE-2024-6519** (medium) — `qemu-hwe` — USN terkait: USN-8161-1, USN-8412-1
- **CVE-2024-8612** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-2243** (medium) — `qemu-hwe` — USN terkait: USN-8161-1, USN-8412-1
- **CVE-2026-3195** (medium) — `qemu-hwe` — USN terkait: USN-8161-1
- **CVE-2026-3196** (medium) — `qemu-hwe` — USN terkait: USN-8161-1
- **CVE-2026-3842** (medium) — `qemu-hwe` — USN terkait: USN-8161-1
- **CVE-2026-3886** (high) — `qemu-hwe` — USN terkait: -
- **CVE-2026-3890** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-5744** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-5761** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-5763** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-6288** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-6425** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-6426** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-6502** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-7180** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-8341** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-8343** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-8348** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-9238** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-12080** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-15251** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-15264** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-15578** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-15705** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-16043** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-16271** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-16288** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-16457** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-17516** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-17588** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-18054** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-18204** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-18410** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-18609** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-41435** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-41436** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-41437** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-41438** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-41439** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-41440** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-48002** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-48003** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-48004** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-48914** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-48915** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-50624** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-50625** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-50626** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-58581** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-58582** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-61402** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-61404** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-61405** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-61406** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-61475** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-61476** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-63109** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-63110** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-63318** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-63319** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-63320** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-63321** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-63322** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-63323** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-63324** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-65928** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-65929** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-66019** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-66020** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-66021** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-66022** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-66899** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-66900** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-77913** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-81627** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-84788** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-93834** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-97889** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-101291** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-111819** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-118490** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-118594** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-124559** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-125683** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-126657** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-127233** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-128868** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-132127** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-135062** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-135813** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-142015** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-142127** (medium) — `qemu-hwe` — USN terkait: -
- **CVE-2026-19411** (medium) — `shim-signed` — USN terkait: -
- **CVE-2026-145576** (medium) — `sqlite3` — USN terkait: -
- **CVE-2026-145577** (medium) — `sqlite3` — USN terkait: -
- **CVE-2026-152923** (medium) — `sqlite3` — USN terkait: -
- **CVE-2026-75900** (medium) — `swtpm` — USN terkait: -
- **CVE-2026-40228** (low) — `systemd` — USN terkait: -
- **CVE-2026-121876** (medium) — `systemd` — USN terkait: -
- **CVE-2024-42040** (medium) — `u-boot` — USN terkait: -
- **CVE-2025-45512** (medium) — `u-boot` — USN terkait: -
- **CVE-2025-70291** (medium) — `u-boot` — USN terkait: -
- **CVE-2025-70292** (medium) — `u-boot` — USN terkait: -
- **CVE-2026-29007** (medium) — `u-boot` — USN terkait: -
- **CVE-2026-29008** (medium) — `u-boot` — USN terkait: -
- **CVE-2026-29009** (medium) — `u-boot` — USN terkait: -
- **CVE-2026-46728** (medium) — `u-boot` — USN terkait: -
- **CVE-2026-71972** (medium) — `u-boot` — USN terkait: -
- **CVE-2026-71973** (medium) — `u-boot` — USN terkait: -
- **CVE-2026-71974** (medium) — `u-boot` — USN terkait: -

Paket scope 0 record hari ini (tetap dilacak): seabios, grub2, polkit, apparmor, genisoimage, netplan.io, iptables, iproute2, bridge-utils, gnupg, cloud-utils, cpu-checker
