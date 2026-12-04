# 2단계 인증 (OTP 앱, M80)

비밀번호로 로그인할 때 휴대폰의 OTP 앱(Google OTP·Google Authenticator, Microsoft Authenticator 등)이
보여 주는 6자리 번호를 함께 받습니다. 비밀번호가 새어 나가도 휴대폰 없이는 로그인할 수 없습니다.

## 켜기 · 끄기

대시보드 → 기기 · 내 계정 → **2단계 인증 (Google OTP)**.

1. 현재 비밀번호를 넣고 "QR 코드 만들기" → 앱에서 QR 코드를 스캔(또는 키 입력, 시간 기준).
2. 10분 안에 앱의 6자리 번호를 넣으면 켜집니다(5번 틀리면 QR 코드를 다시 만듭니다).
3. **복구 코드 10개**가 한 번만 나옵니다. 휴대폰이 없을 때 번호 대신 하나씩 한 번 쓸 수 있습니다.

끄려면 현재 비밀번호와 앱 번호(또는 복구 코드)가 필요합니다.

## 로그인

- 비밀번호가 맞으면 서버가 `otp_required`로 답하고, 대시보드는 번호 칸을 보여 줍니다(`POST /api/v1/auth/login`의 `otp`).
- 번호는 앞뒤 30초까지 받아 주고, **한 번 쓴 번호는 다시 받지 않습니다**. 실패는 비밀번호 실패와 같은 시도 제한에 셉니다.
- 메일로 받은 **임시 비밀번호로 로그인할 때도** 번호가 필요합니다. 번호가 틀리면 원래 비밀번호는 그대로입니다
  (메일함만 빼앗겨서는 계정을 가져갈 수 없습니다).
- Google·Apple 로그인은 그 계정 자체의 보호(각 서비스의 2단계 인증)를 따르며, 이 번호를 묻지 않습니다.
- **앱(휴대폰)에서 비밀번호로 로그인하는 계정**은 아직 앱에 번호 칸이 없어 로그인되지 않습니다. 앱은 Google·Apple 로그인을 쓰세요.

## 휴대폰과 복구 코드를 모두 잃었을 때

서버 컴퓨터에서(서버를 멈춘 뒤):

```sh
withalbum-server admin disable-otp -login <이메일>
# Docker
docker compose stop withalbum
docker compose run --rm withalbum admin disable-otp -login <이메일>
docker compose up -d
```

## 저장

- 비밀(secret)은 서버가 번호를 계산해야 하므로 DB(`users.totp_secret`)에 그대로 둡니다. DB 백업에도 들어가므로
  백업은 지금처럼 안전한 디스크에 둡니다. 복구 코드는 SHA-256만 저장합니다.
- 마이그레이션 0026(`users.totp_*`, `totp_pending`, `totp_recovery_codes`). 감사 기록: `account.totp_enabled`,
  `account.totp_disabled`, `account.totp_recovery_used`, 로그인 실패 `otp_required`·`otp_invalid`.
- QR 코드는 서버가 PNG로 만듭니다(`rsc.io/qr`, BSD-3-Clause). 외부 서비스로 보내지 않습니다.
