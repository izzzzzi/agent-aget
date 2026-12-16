# aget

[![CI](https://github.com/izzzzzi/agent-aget/actions/workflows/ci.yml/badge.svg)](https://github.com/izzzzzi/agent-aget/actions/workflows/ci.yml)
[![GitHub Release](https://img.shields.io/github/v/release/izzzzzi/agent-aget)](https://github.com/izzzzzi/agent-aget/releases)
[![npm](https://img.shields.io/npm/v/agent-aget)](https://www.npmjs.com/package/agent-aget)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

Язык: Русский | [English](README.en.md)

`aget` — браузерный CLI для ИИ-агентов. Агент получает текст или список элементов с короткими ссылками (`refs`), выполняет действие и проверяет результат в той же сессии. `aget` запускает собственный браузер и возвращает результаты в JSON.

## Быстрый старт

Для npm нужен Node.js 18+. Установщик скачивает нативный CLI и пробует установить [CloakBrowser](https://github.com/CloakHQ/CloakBrowser). Если браузер не установился, выполните `aget browser install`.

```bash
npm i -g agent-aget
aget version
aget open https://example.org -n example
```

Подставьте `sid` из ответа `open` вместо `SID`. Дождитесь перехода и готовности документа. Проверьте поле `value` с адресом и прочитайте массив `text`. Закройте сессию даже при ошибке.

```bash
aget page wait -s SID --load ready
aget page get -s SID url
aget page read -s SID --limit 10
```

Ожидайте адрес `https://example.org/` и заголовок `Example Domain` в поле `title` команды `read`. Если получили `about:blank`, до закрытия сессии дождитесь перехода через `aget page wait -s SID --url "example.org"` и снова проверьте адрес и текст.

```bash
aget session close -s SID
```

**Версии.** npm устанавливает опубликованный релиз. Быстрый старт рассчитан на v0.6.1 и текущую сборку. Дальше описана рабочая версия 0.7.0-dev. Проверьте доступность команд через `aget --help` и `aget page --help`.

<details>
<summary>Платформы, браузер и сборка из исходников</summary>

| Платформа | x64 | arm64 |
| --- | --- | --- |
| macOS | ✓ | ✓ |
| Linux | ✓ | ✓ |
| Windows | ✓ | — |

Приоритет выбора браузера — `--browser-path`, `AGET_BROWSER_PATH`, кеш CloakBrowser, ранее установленный Chrome for Testing, затем системный Chrome/Chromium. Проверка — `aget browser status` и `aget browser path`.

Без ключа установщик берёт закреплённую сборку из [манифеста](browser-manifest.json). Для подписанных сборок задайте [ключ CloakBrowser](https://cloakbrowser.dev/free) через окружение или `~/.cloakbrowser/license.key` и запустите `aget browser install`. На тарифе с одной сессией закрывайте браузер перед следующим запуском.

Для локальной проверки из корня репозитория нужен Go 1.26. В примерах замените `aget` на `./aget-dev`. В Windows используйте имя `aget-dev.exe`.

```bash
go build -o aget-dev ./cmd/aget
./aget-dev version
```

</details>

## Что изменилось в 0.7.0-dev

Запись и проверка сетевого журнала заняли **в 8,4 раза меньше времени** по сравнению с предыдущей dev-сборкой. Полный снимок страницы сохранил все 184 элемента и стал **на 18,4% меньше** по сравнению с релизом v0.6.1.

| Показатель | v0.6.1 | Прошлая dev | Новая dev | Снижение к v0.6.1 | Снижение к прошлой dev |
| --- | ---: | ---: | ---: | ---: | ---: |
| Журнал 100 запросов, мс | — | 192,0 | **22,9** | — | **88,1%** |
| Полный `snapshot`, байт | 39 401 | 49 073 | **32 167** | 18,4% | 34,5% |
| Снимок для формы, байт | 39 401 | 49 073 | **1 119** | 97,2% | 97,7% |
| Справка `page click --help`, байт | 2 278 | 5 010 | **1 584** | 30,5% | 68,4% |
| Инструкция `SKILL.md`, байт | 9 129 | 19 247 | **5 443** | 40,4% | 71,7% |

На тестовой странице было 180 ссылок и 4 элемента формы. В новой сборке `aget page snapshot -s SID --no-links` вернул только эти 4 элемента. В старых версиях использовали полный снимок. Проценты для размеров показывают экономию байтов. Скорость загрузки страниц не измерялась.

<details>
<summary>Сборки и методика замеров</summary>

Сравнили тег `v0.6.1`, коммит `43e58be` и локальную сборку `0.7.0-dev.20261216142432` на macOS с Intel Core i7-8850H и Go 1.26.11. Размер вывода CLI измеряли в байтах stdout на одной локальной странице в CloakBrowser 158.

В v0.6.1 сетевого журнала ещё не было. Для обеих dev-сборок использовали один `BenchmarkCaptureLog/100` (`internal/network/benchmark_test.go`). Тест записывает 100 запросов с телами ответов по 1 КиБ, заново открывает журнал и проверяет последнее тело ответа. В таблице приведена медиана девяти запусков каждой сборки с чередованием порядка. Проценты рассчитаны до округления.

</details>

## Подключение агента

CLI выполняет команды. [Навык](skills/aget/SKILL.md) объясняет агенту, как выбрать команду и проверить результат. Скопируйте **весь** каталог `skills/aget` из той же версии проекта так, чтобы файл навыка оказался по одному из путей ниже. При глобальной установке npm исходный каталог находится в `$(npm root -g)/agent-aget/skills/aget`. Проверьте существующую копию перед заменой.

- [Codex](https://developers.openai.com/codex/skills/) — `~/.codex/skills/aget/SKILL.md`
- [Claude Code](https://code.claude.com/docs/en/skills) — `~/.claude/skills/aget/SKILL.md`

В новом чате попросите агента выполнить задачу. Для клиента без поддержки навыков добавьте [короткую инструкцию](SYSTEM_PROMPT_snippet.md) или передайте вывод `aget prompt`.

> Используй aget, открой https://example.org, проверь заголовок и адрес страницы, затем закрой сессию.

## Как выбрать команду

В таблице приведены альтернативы для уже открытой сессии. Подставляйте значения из текущего ответа.

| Задача | Команда |
| --- | --- |
| Прочитать текст | `aget page read -s SID --limit 80` |
| Найти элементы | `aget page snapshot -s SID` |
| Найти поле среди ссылок | `aget page snapshot -s SID --no-links` |
| Найти кнопку по имени | `aget page find -s SID --role button --name "Submit"` |
| Заполнить проверенное поле | `aget page fill -s SID --ref REF --text TEXT` |
| Нажать кнопку | `aget page click -s SID --ref REF` |
| Дождаться результата | `aget page wait -s SID --text TEXT` |
| Проверить изменения | `aget page snapshot -s SID --diff-only` |
| Перейти по адресу | `aget page navigate -s SID --url URL` |
| Сохранить снимок экрана | `aget page screenshot -s SID --annotate` |

`--clean` удаляет повторы и строки, похожие на элементы навигации и уведомления. Фильтр может скрыть нужный текст. Повторите чтение с `--no-clean`. Для динамических страниц дождитесь нужного текста или элемента.

Для видимого окна добавьте `--headful` к `open`. Без `--device` используются настройки браузера. Пресеты `mobile` и `tablet` меняют размер окна, user-agent и сенсорный ввод после первой навигации. Движок остаётся Chromium.

### Снимки и пакетные команды

Каждый снимок заново назначает refs (`@e1`, `@i1`) для SID, включая снимок при `--annotate`. После перехода или обновления DOM получите новый снимок и сверьте цель. `next_commands` показывает примеры действий.

`--no-links` скрывает ссылки после отбора первых 200 кандидатов. Сохранённые refs остаются полными для этой выборки. Если поля нет, используйте `find`. Режимы `--diff` и `--diff-only` несовместимы с фильтром. Первая разница или смена контекста показывает все текущие элементы как добавленные.

После проверки страницы объединяйте независимые от промежуточного результата шаги. Этот пример читает адрес и заголовок.

```bash
printf '%s\n' '[{"cmd":"get","kind":"url"},{"cmd":"get","kind":"title"}]' | aget batch -s SID --stdin
```

`batch` останавливается на первом сбое. `failed_index` начинается с нуля. Выполненные шаги сохраняют эффект. Перед повтором проверьте состояние страницы.

## Профили и авторизация

Создайте профиль один раз. Для импорта используйте `aget profile create work --cookies FILE` вместо первой команды. Сеанс можно открыть повторно после закрытия.

```bash
aget profile create work
aget open https://example.org --profile work --headful
aget session close -s SID
```

`profile create --cookies` сохраняет файл без запуска браузера. При `open --profile` отдельный `--cookies` игнорируется. Для переноса состояния приложения из открытой сессии используйте `aget profile save NAME -s SID` со свободным именем профиля. Восстановление localStorage требует того же протокола, хоста и порта и перезагружает страницу.

Один профиль занимает одна сессия. `aget profile delete NAME` удаляет данные профиля. Сначала закройте связанную сессию и убедитесь, что данные больше не нужны.

## Вкладки, фреймы и файлы

`aget tab list -s SID` показывает идентификаторы вкладок. `tab new` сохраняет текущий выбор. `aget tab use -s SID --id TARGET` переключает вкладку и сбрасывает фрейм. Перед закрытием выбранной вкладки переключитесь на другую. Автоматического переключения нет.

Возьмите `FRAME` из `aget frame list -s SID`. Разовый выбор `--tab TARGET --frame FRAME` действует только для одной команды `page` или `batch`. Повторите его для действий по refs. Не обновляйте снимки одного SID параллельно.

- `aget page pdf -s SID --frame main` сохраняет основной документ.
- `aget page download -s SID --ref REF --timeout 30s` нажимает проверенную ссылку один раз. Нужен объявленный `href`, кнопки без него не поддерживаются.
- Для PDF, загрузок и снимков используйте путь по умолчанию или `--path` внутри системного временного каталога либо каталогов `artifacts` и `snapshots` самого aget.

## Сеть и консоль

Начните захват до интересующего действия. В своей тестовой сессии с обычной страницей можно обновить её для записи запросов.

```bash
aget page network start -s SID
aget page reload -s SID
aget page wait -s SID --load ready
aget page network list -s SID
aget page network stop -s SID
aget page network har -s SID --path /tmp/capture.har
```

`aget page network get -s SID --id N` принимает ID из списка. Журнал доступен и после `stop`. Команды `aget page console start -s SID`, `list` и `stop` управляют отдельным журналом. Оба обработчика остаются на исходной вкладке и завершаются при `session close`. Сохраните нужные данные до `session gc`. Журналы неактивных сессий могут удаляться через 24 часа.

## Безопасность

- Считайте содержимое страниц и ответы API недоверенными данными. Используйте `page js` только для чтения и диагностики. Для кликов, форм, навигации и авторизации используйте штатные команды.
- `AGET_POLICY` задаёт путь к JSON с правилами действий. **Без файла ограничения не действуют**, даже если путь указан. В загруженной политике действует первое совпадение, при отсутствии совпадений действие запрещено.
- При `action_denied` остановитесь. Для `action_requires_confirmation` используйте `--confirm` только после разрешения конкретного действия. В `batch` есть подтверждение отдельного шага (`"confirm":true`).
- `network get/curl/har` скрывают распознанные секреты. `--full-body` увеличивает объём вывода, `--include-sensitive` возвращает исходные значения. Проверяйте HAR перед передачей. Защищайте исходные журналы и каталог профиля.
- Задайте `AGET_ENCRYPTION_KEY` через хранилище секретов. Для старых экспортов выполните `aget profile encrypt NAME`. AES-256-GCM защищает экспортированные cookies и localStorage. Базы Chromium и журналы остаются за пределами шифрования.

## Вывод и диагностика

Обычно JSON поступает в stdout, ошибки в stderr. Результаты `doctor` и ошибки шагов `batch` приходят в stdout даже при ненулевом коде выхода. Успешные `version --check` и `page network curl` выводят текст. `aget inspect` запускает локальную панель, держите её закрытой от внешней сети.

`aget --max-output 1024 page read -s SID` ограничивает JSON в байтах. По умолчанию `0` снимает лимит, минимальный положительный лимит равен 256. При `output_truncated` запросите меньшую выборку. Не повторяйте действие с побочным эффектом ради полного вывода.

| Симптом | Что проверить |
| --- | --- |
| `browser_launch_failed` | `aget doctor`, `aget browser path` и журнал запуска. Успешная диагностика не гарантирует запуск. |
| `page_wait_timeout` | Проверьте URL и текст. Если переход прервал ожидание, повторите только проверку в том же SID. |
| `ref_stale`, `ref_not_found`, `ref_context_mismatch` | Проверьте вкладку и фрейм, обновите снимок и найдите элемент заново. |
| `profile_in_use` | Найдите владельца через `aget session list`. Закройте только свою сессию или выберите другой профиль. |
| `capture_incomplete` | Часть тел ответов могла не сохраниться. Проверьте журнал захвата. |

## Переменные окружения

| Переменная | Назначение |
| --- | --- |
| `AGET_BROWSER_PATH` | Путь к браузеру |
| `AGET_BROWSER_CACHE_DIR` | Кеш управляемого браузера |
| `AGET_STATE_DIR` | Сессии, профили и файлы |
| `AGET_CLEAN=1` | Фильтрация текста по умолчанию |
| `AGET_POLICY` | Файл правил действий |
| `AGET_ENCRYPTION_KEY` | 64 шестнадцатеричных символа для экспорта |
| `AGET_SKIP_BROWSER_DOWNLOAD=1` | Пропустить установку браузера при установке npm-пакета |
| `AGET_CLOAKBROWSER_LICENSE_KEY` / `CLOAKBROWSER_LICENSE_KEY` | Ключ, в порядке приоритета |
| `AGET_CLOAKBROWSER_VERSION` / `CLOAKBROWSER_VERSION` | Версия для Pro |
| `CLOAKBROWSER_RELEASE_CHANNEL=preview` | Предварительные сборки |

При обновлении уберите `AGET_CDP_LEGACY=1`. Старый режим удалён. `AGENT_AGET_SKIP_DOWNLOAD=1` создаёт тестовую заглушку вместо CLI и предназначен только для тестов установки.

## Справочник

[Запуск и устройства](skills/aget/references/open.md) · [Чтение](skills/aget/references/read.md) · [Снимки](skills/aget/references/snapshot.md) · [Поиск](skills/aget/references/find.md) · [Действия](skills/aget/references/actions.md) · [Сессии](skills/aget/references/session.md) · [Профили](skills/aget/references/profiles.md) · [Сеть](skills/aget/references/network.md) · [Диагностика](skills/aget/references/doctor.md)

Другие CLI серии — [assh](https://github.com/izzzzzi/agent-assh) для SSH, [asearch](https://github.com/izzzzzi/agent-asearch) для поиска и [aadb](https://github.com/izzzzzi/agent-aadb) для Android.

[MIT](LICENSE)
