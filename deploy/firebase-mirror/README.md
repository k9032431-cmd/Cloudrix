# Зеркало подписки на Firebase

Ссылка подписки на домене `ПРОЕКТ.firebaseapp.com`. Приложение (Happ, v2RayTun…)
скачивает подписку с Firebase, а маленькая функция пересылает запрос в панель
**вместе с Device ID и моделью телефона**. В отличие от Google Drive, привязка
устройств, лимит и список устройств работают. Админка через зеркало недоступна:
пропускаются только ссылки подписки.

Нужно: аккаунт Google, банковская карта (тариф Blaze; на подписки хватает
бесплатного лимита), компьютер с Windows, macOS или Linux.

## 1. Панель
1. Обновите панель: `cloudrix-manager` → 1.
2. **Настройки → Подписка → Защита**: в «Зеркальная ссылка подписки» пока
   впишите `https://temp.firebaseapp.com` и сохраните — появится
   **«Секрет зеркала»**. Скопируйте его.

## 2. Проект Firebase
1. https://console.firebase.google.com → **Create a project** → имя, например
   `myvpn-sub` (из него будет адрес) → Google Analytics можно выключить.
2. Слева внизу **Upgrade** → **Blaze** → привяжите карту. Задайте бюджет,
   например 1 $, чтобы получать письмо при расходах.

## 3. Компьютер
1. Установите Node.js LTS: https://nodejs.org
2. Скачайте репозиторий: https://github.com/k9032431-cmd/Cloudrix/archive/refs/heads/main.zip
   и распакуйте.
3. Откройте PowerShell (или терминал) в папке `Cloudrix-main\deploy\firebase-mirror`.
4. Выполните:
   ```
   npm install -g firebase-tools
   firebase login
   firebase use --add
   ```
   В `firebase use --add` выберите свой проект, псевдоним — `default`.
5. В папке `functions` скопируйте `.env.example` в `.env` и заполните:
   ```
   PANEL_URL=https://ваш-домен-панели:порт
   MIRROR_SECRET=секрет из панели
   SUB_PATH=/sub
   ```
6. Установите зависимости и опубликуйте:
   ```
   cd functions
   npm install
   cd ..
   firebase deploy
   ```
   В конце будет `Hosting URL: https://ПРОЕКТ.web.app`.

## 4. Готово
1. В панели замените адрес зеркала на `https://ПРОЕКТ.firebaseapp.com`
   (именно **firebaseapp.com**: `web.app` может быть заблокирован) и сохраните.
2. Пользователь → вкладка **Subscription** → **Зеркало**: эту ссылку (или
   «Happ», она тоже пойдёт через зеркало) давайте пользователям.
3. Проверка: откройте ссылку в браузере без VPN — должна открыться страница
   подписки. После обновления подписки в Happ устройство появится во вкладке
   **Устройства** с настоящим IP.

## Если не работает
- `panel is unreachable` — неверный `PANEL_URL` или панель не открывается из
  интернета (порт закрыт).
- `mirror is not configured` — нет файла `functions/.env` или он пустой;
  исправьте и снова `firebase deploy`.
- Устройство показывается с IP Google — секрет в `.env` не совпадает с
  секретом в панели.
- Логи функции: консоль Firebase → **Functions** → `mirror` → **Logs**.
