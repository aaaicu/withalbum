# 위드앨범 · WithAlbum

**가족 사진을 우리 집 컴퓨터에 보관하고, 가족끼리 앨범으로 나눠 보는 서비스입니다.**
사진 원본은 내 Mac(또는 Linux)의 디스크에 그대로 보관되고, 가족은 iOS·Android 앱으로 올리고 봅니다.

> **직접 서버를 운영해야 합니다.** 위드앨범은 클라우드 서비스가 아닙니다. 집에 켜 두는 컴퓨터 한 대(권장: Mac mini + 외장 SSD)에 서버를 설치하고, 그 컴퓨터의 관리자가 가족 계정을 만들고 백업을 책임집니다.
>
> **지금은 실험판(prerelease, `v0.1.0-alpha`)입니다.** 데이터 형식이 바뀔 수 있으니 업데이트 전에 꼭 백업하고, 다른 곳에 사본이 없는 사진의 유일한 보관 장소로 쓰지 마세요.

## 지원 플랫폼

| 경로 | 대상 | 상태 |
|---|---|---|
| **Mac (기본)** | Apple Silicon·Intel Mac, macOS 12 이상(메뉴 막대 앱은 13 이상) | 메뉴 막대 앱 DMG(Apple 서명·공증, macOS 13 이상)와 실행 파일 ZIP 배포 중. [docs/INSTALL_MACOS.md](docs/INSTALL_MACOS.md) |
| **iOS · Android 앱** | 가족 휴대폰 | 비공개 시험 중, 스토어 미출시 |
| Docker (고급·실험판) | Docker Desktop(Mac) · Docker Engine(Linux) | 소스에서 이미지 빌드. [docs/DOCKER.md](docs/DOCKER.md) |
| Linux · Raspberry Pi (고급·실험판) | AMD64 · ARM64 · ARMv7 | 실행 파일 tar.gz 배포 중, 실기기 설치 미검증. [docs/INSTALL_LINUX.md](docs/INSTALL_LINUX.md) |

## 다운로드

[**GitHub Releases — 최신 버전**](https://github.com/aaaicu/withalbum/releases/latest)

| 파일 | 컴퓨터 |
|---|---|
| `WithAlbumServer_<버전>.dmg` | Mac 메뉴 막대 앱(Apple Silicon·Intel, 서명·공증) — SHA-256은 릴리스 노트에 |
| `withalbum-server_<버전>_darwin_arm64.zip` | Apple Silicon Mac (M1 이후) |
| `withalbum-server_<버전>_darwin_amd64.zip` | Intel Mac |
| `withalbum-server_<버전>_linux_amd64.tar.gz` / `linux_arm64` / `linux_armv7` | Linux PC · Raspberry Pi(64비트 / 32비트) |
| `checksums.txt` | 모든 파일의 SHA-256 |

받은 파일은 `shasum -a 256 -c checksums.txt --ignore-missing`로 확인하세요. 버전마다 바뀐 점과 이전 버전에서 올리는 방법은 [릴리스 노트](docs/releases/)와 [CHANGELOG](CHANGELOG.md)에 있습니다.

## 5분 시작 (Mac)

```sh
# 1) 받기와 확인 (터미널로 받으면 macOS 격리 속성이 붙지 않습니다)
V=0.1.0-alpha.39
curl -LO https://github.com/aaaicu/withalbum/releases/download/v$V/withalbum-server_${V}_darwin_arm64.zip
curl -LO https://github.com/aaaicu/withalbum/releases/download/v$V/checksums.txt
shasum -a 256 -c checksums.txt --ignore-missing
unzip withalbum-server_${V}_darwin_arm64.zip -d withalbum && cd withalbum

# 2) 실행 — 처음이면 설치 모드로 뜨고 12자리 설치 코드를 보여 줍니다
./withalbum-server
```

3. 같은 Mac의 브라우저에서 **http://127.0.0.1:8787/setup** 을 열고 설치 코드를 넣습니다.
4. 사진을 보관할 디스크(외장 SSD 권장)를 고르고, 관리자 이메일·비밀번호를 정합니다.
5. 관리 화면에서 휴대폰을 연결하려면 **집 안 연결(LAN)** 을 켭니다 — 메뉴 막대 앱의 "LAN에서 접속 허용", 또는 `-tls -allow-lan`으로 다시 시작([설치 안내](docs/INSTALL_MACOS.md#같은-집-lan의-기기에서-접속하기-tls-필수)). 앱에서 연결 QR을 비추면 됩니다.

로그인할 때 자동으로 시작하기, 메뉴 막대 앱, 콘솔 명령은 [docs/INSTALL_MACOS.md](docs/INSTALL_MACOS.md)를 보세요.

## 집 밖에서 연결

기본은 **집 Wi-Fi에서만** 연결됩니다. 밖에서도 쓰려면 둘 중 하나를 직접 고르세요. 공유기 포트포워딩은 지원하지 않습니다.

| 방식 | 누가 들어올 수 있나 | 필요한 것 |
|---|---|---|
| **사설 VPN (권장)** | 내 Tailscale 네트워크(tailnet)에 들어온 기기만 | 서버 Mac과 가족 휴대폰 모두 Tailscale 앱 |
| **공개 Funnel** | **인터넷의 누구나 로그인 화면까지** 닿음(사진은 로그인·권한 뒤) | 서버 Mac만 Tailscale. 2단계 인증을 켜 두세요 |

설정 방법과 노출 범위: [docs/FUNNEL.md](docs/FUNNEL.md#집-밖에서-접속-켜기-사용자-안내). 서버를 집 안 다른 기기와 떼어 놓으려면 [docs/HOME_NETWORK_ISOLATION.md](docs/HOME_NETWORK_ISOLATION.md).

## 백업

사진 원본과 DB를 **다른 디스크**에 복사해 두세요. 저장소와 같은 디스크의 백업은 디스크 고장에 대비하지 못합니다.

- 관리 화면 → **백업·복구**: 백업 폴더 지정(이 Mac에서), 지금 백업, 매일·매주 자동 백업, 백업 검증, 복원.
- 앨범에서 완전히 지운 사진은 그 사진이 든 마지막 백업이 정리될 때 백업에서도 지워집니다(매일 백업·14개 보관이면 약 14일 뒤). 계속 남기려면 "남길 백업 수"를 "모두 남김"으로 두세요.
- 콘솔: `withalbum-server backup -to <백업 폴더>`, `verify -hash`, `restore -from <스냅샷>`.
- 업데이트 전에는 꼭 백업하세요. 절차와 복원 훈련: [docs/BACKUP_RESTORE.md](docs/BACKUP_RESTORE.md).

## 업데이트

1. 관리 화면 → 백업·복구 → **지금 백업**(또는 `backup -to`)이 끝날 때까지 기다립니다.
2. 서버를 멈추고(메뉴 막대 앱 "멈춤" 또는 Ctrl+C) 새 버전의 실행 파일로 바꿉니다. 저장소 폴더·TLS 지문·계정은 그대로입니다.
3. 다시 시작하면 필요한 DB 변경을 스스로 적용합니다. 해당 버전의 [릴리스 노트](docs/releases/)에 DB 변경 여부가 적혀 있습니다.

Docker는 [docs/DOCKER.md](docs/DOCKER.md#6-운영)의 "새 버전으로"를 따르세요.

## 문서

| 문서 | 내용 |
|---|---|
| [docs/INSTALL_MACOS.md](docs/INSTALL_MACOS.md) | Mac 설치·메뉴 막대 앱·자동 시작·LAN |
| [docs/INSTALL_LINUX.md](docs/INSTALL_LINUX.md) | Linux·Raspberry Pi (고급·실험판) |
| [docs/DOCKER.md](docs/DOCKER.md) | Docker 격리 구성 (고급·실험판) |
| [docs/FUNNEL.md](docs/FUNNEL.md) | 집 밖 연결 |
| [docs/BACKUP_RESTORE.md](docs/BACKUP_RESTORE.md) | 백업·복원·무결성 검사 |
| [docs/ADMIN_EMAIL.md](docs/ADMIN_EMAIL.md) | 비밀번호 초기화 메일 |
| [docs/SIGN_IN.md](docs/SIGN_IN.md) | Google·Apple 로그인 |
| [docs/API_v2.yaml](docs/API_v2.yaml) | 앱과 서버 사이의 API 규격 |
| [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md) | 개발자용: 설계·코드 상태·알려진 제약·빌드 |

## 보안 · 지원

- 보안: 정식 비공개 신고 창구는 아직 준비 중입니다([SECURITY.md](SECURITY.md)). 공개 이슈에 재현 가능한 공격 방법을 적지 말아 주세요.
- 버그·질문: [GitHub Issues](https://github.com/aaaicu/withalbum/issues).

## 라이선스

[GNU AGPL-3.0](LICENSE). 제3자 고지는 [NOTICE](NOTICE)와 [third_party/](third_party/).
