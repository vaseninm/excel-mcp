from pathlib import Path
import json, html, collections, zipfile
from PIL import Image, ImageOps, ImageDraw, ImageFont
OUT = Path(__file__).resolve().parents[1]
data = json.loads((OUT/'manifest.json').read_text())
screens = data['screens']
json_data=json.dumps(screens,ensure_ascii=False).replace('<','\\u003c')
page='''<!doctype html><html lang="ru"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Excel MCP — все экраны мастера</title>
<style>*{box-sizing:border-box}body{margin:0;background:#181a18;color:#f3f0df;font:15px/1.5 system-ui,sans-serif}header{padding:28px 4vw 20px;background:#252820;border-bottom:1px solid #45483c}h1{font-size:28px;margin:0 0 8px}p{max-width:1050px;color:#c9c8b8}a{color:#f3e3b0}nav{position:sticky;top:0;z-index:2;background:#20231ff2;padding:12px 4vw;display:flex;gap:10px;align-items:center;flex-wrap:wrap;border-bottom:1px solid #45483c}input,select,button{font:inherit;background:#34382e;color:#f7f2df;border:1px solid #595c4b;border-radius:8px;padding:8px 12px}input{min-width:260px;flex:1}button{cursor:pointer}button.active{background:#f3e3b0;color:#252820}#count{color:#c6c7b8;font-size:13px}main{padding:20px 4vw}.group-title{font-size:22px;margin:24px 0 16px}.grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(300px,1fr));gap:20px}article{background:#24271f;border:1px solid #45483c;border-radius:12px;overflow:hidden}article .body{padding:14px}h2{font-size:17px;margin:0 0 6px}.id{font:12px ui-monospace,monospace;color:#bbbfa8}.meta{font-size:12px;color:#b4baa6;margin:8px 0}article img{display:block;width:100%;height:365px;object-fit:contain;object-position:top;background:#161814;cursor:zoom-in}article p{font-size:13px;margin:8px 0}.links{display:flex;gap:12px;font-size:13px}details{margin-top:10px;font-size:13px}pre{white-space:pre-wrap;max-height:360px;overflow:auto;font:12px/1.5 system-ui,sans-serif}dialog{border:1px solid #777a62;border-radius:12px;background:#1b1e18;color:#fff;max-width:95vw;max-height:95vh;padding:16px}dialog::backdrop{background:#000c}dialog img{display:block;max-width:85vw;height:auto;margin:auto}dialog button{position:sticky;top:0;float:right}footer{padding:30px 4vw;color:#b4baa6}</style>
<header><h1>Excel MCP — экраны и состояния мастера</h1><p>__COUNT__ состояний. Для каждого — обычный вид, раскрытые подробности, полная высота и точные тексты. Это изображения текущего AppKit-интерфейса на тестовых данных, а не макеты. Настройка, удаление, работа с Excel и системное SSL-разрешение не выполнялись.</p><a href="map.md">Карта логики</a> · <a href="texts.md">Все тексты и кнопки</a> · <a href="manifest.json">Состояния в JSON</a> · <a href="overview.png">Обзор основных экранов</a></header>
<nav><input id="q" placeholder="Найти по тексту, кнопке или коду состояния"><select id="group"><option value="">Все разделы</option></select><button id="normal" class="active">Обычный вид</button><button id="details">Подробности</button><label><input id="full" type="checkbox" style="min-width:0"> Полная высота</label><span id="count"></span></nav><main id="main"></main><footer>Системные окна macOS (пароль, выбор файла/папки, сохранение диагностики) не воспроизводились: это внешние диалоги, зависящие от ОС. Комбинации выбора клиентов с одинаковой компоновкой не размножались; все типы состояний, причины диагностики и 29 ресурсных операций представлены.</footer><dialog id="zoom"><button onclick="document.getElementById('zoom').close()">Закрыть ×</button><img alt="Экран в полном размере"></dialog>
<script>const screens=__DATA__;let detailed=false;const $=id=>document.getElementById(id);const esc=s=>String(s).replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
for(const group of [...new Set(screens.map(s=>s.group))].sort()){$('group').insertAdjacentHTML('beforeend','<option>'+esc(group)+'</option>')}
function render(){const q=$('q').value.toLowerCase(),group=$('group').value,full=$('full').checked;const selected=screens.filter(s=>(!group||s.group===group)&&JSON.stringify(s).toLowerCase().includes(q));$('count').textContent=selected.length+' / '+screens.length;const groups=[...new Set(selected.map(s=>s.group))].sort();$('main').innerHTML=groups.map(g=>'<div class="group-title">'+esc(g)+'</div><div class="grid">'+selected.filter(s=>s.group===g).map(s=>{const v=s.variants.find(v=>v.details===detailed)||s.variants[0],img=full?v.fullImage:v.image,copy=v.widgets.map(w=>w.kind==='button'?'[Кнопка'+(w.enabled?'':', недоступна')+'] '+w.text:w.text).join('\\n');return '<article id="'+esc(s.id)+'"><div class="body"><h2>'+esc(s.label)+'</h2><div class="id">'+esc(s.id)+'</div><div class="meta">page: '+esc(v.page)+' · шаг '+v.userStep+' · '+(v.busy?'выполнение':'ожидание действия')+'</div></div><img loading="lazy" src="'+esc(img)+'" alt="'+esc(s.label)+'" onclick="zoom(this.src)"><div class="body"><p>'+esc(s.trigger)+'</p><div class="links"><a href="'+esc(img)+'" target="_blank">Открыть PNG</a><a href="'+esc(v.fullImage)+'" target="_blank">Вся высота</a></div><details><summary>Тексты и кнопки</summary><pre>'+esc(copy)+'</pre></details></div></article>'}).join('')+'</div>').join('')}
function zoom(src){$('zoom').querySelector('img').src=src;$('zoom').showModal()}$('q').oninput=render;$('group').onchange=render;$('full').onchange=render;$('normal').onclick=()=>{detailed=false;$('normal').classList.add('active');$('details').classList.remove('active');render()};$('details').onclick=()=>{detailed=true;$('details').classList.add('active');$('normal').classList.remove('active');render()};render();</script></html>'''
(OUT/'index.html').write_text(page.replace('__COUNT__',str(len(screens))).replace('__DATA__',json_data))
map_lines=['# Карта экранов мастера Excel MCP','',f'Выгружено **{len(screens)} состояний** текущего интерфейса. На каждом обычный вид и «Подробности»; отдельно сохранена полная высота. Данные тестовые.','',
'## Основной путь','',
'1. Открытие → проверка приложения → поиск Excel и клиентов → выбор приложений.',
'2. «Начать настройку» → свежий план → подготовка → отдельное разрешение macOS → выполнение шагов.',
'3. Подключение Excel: закрыть Excel → открыть Excel → открыть панель в нужной книге → получить свежие подтверждения.',
'4. Готовность: показывается после проверки локального состояния, HTTPS, системного SSL-доверия, службы, ресурсов панели, манифеста и книги.',
'5. «Подробнее» открывает диагностику и обслуживание. Можно добавить клиентов, обновить приглашение, восстановить один ресурс или удалить установку.',
'', '## Независимые ветви','',
'- Нет Excel / клиента / подтверждённого профиля → уточнение или повторная проверка.',
'- Существующая установка → свежая диагностика; при отсутствии манифеста — добавление надстройки; при старых ресурсах панели — обновление службы.',
'- Истёкшее приглашение → отдельный план обновления приглашения; настройки работающего клиента автоматически не меняются.',
'- Ошибка / отмена → проверка сохранившихся шагов, без автоматического повтора.',
'- Восстановление → новый план одного ресурса → отдельное подтверждение → результат → повторная диагностика.',
'- Удаление → план → отдельное удаление SSL-доверия при необходимости → отдельное решение о recovery → полный или частичный результат.',
'', '## Где находится логика','',
'- `source/WizardPresentation.swift`: состояния, переходы, готовность Excel, обработка ошибок и согласий.',
'- `source/WizardWindow.swift`: отображение, кнопки, выбор клиентов, дополнительные условия и запуск действий.',
'- `source/WizardWire.swift`: допустимые состояния и причины диагностики, разбор сообщений.',
'- `source/WizardMaintenance.swift`: планы обслуживания, 29 ресурсных операций и подтверждения удаления.',
'- `source/WizardProcessBridge.swift`: порядок сообщений, согласования, завершение процесса, отмена.',
'', '## Наблюдения для обсуждения рефакторинга','',
'- Пять внутренних страниц (`clients`, `changes`, `setup`, `activation`, `status`) отображаются как четыре пользовательских шага. Несколько разных ветвей используют один шаг.',
'- Проверка состояния при обычном запуске сначала переводит модель на страницу выбора приложений; фоновая проверка обрабатывается иначе.',
'- Заголовок сначала определяется моделью представления, затем может заменяться внутри `render()`. Получается несколько мест, задающих смысл одного экрана.',
'- `render()` вызывает наблюдение процессов Excel, которое меняет модель. Отображение и переходы состояния связаны.',
'- Общий экран «Готово» определяется готовностью Excel. Ошибки диагностики клиента могут сосуществовать с ним и быть видимы только в подробностях; это отдельно показано в диагностических вариантах.',
'- Планы, результаты и согласия обслуживания используют одну страницу с разными наборами кнопок и подтверждений.',
'- Эти пункты — материал для согласования. Продуктовая логика при выгрузке не менялась.',
'', '## Границы выгрузки','',
'Изображения получены из реального AppKit-рендерера с синтетическими сообщениями. Временная экспортная копия имитирует флаги занятости и ожидания согласия, чтобы показать кнопки без запуска дочерних процессов. Исходники приложения сохранены отдельно без этих изменений. Планы первой установки в обычном потоке могут быть кратковременными; в ручном/расширенном потоке они доступны для просмотра.',
'',
'Не воспроизводились системные окна пароля/Keychain, выбора путей, сохранения файла и рабочие окна Excel. Они не являются экранами самого мастера. Комбинации клиентов, не меняющие структуру экрана, представлены типовыми вариантами.',
'', '## Каталог','', '| ID | Экран | Внутренняя страница | Шаг | Условие |','|---|---|---|---|---|']
texts=['# Тексты и кнопки всех экранов','', 'Текст взят из видимых AppKit-элементов. Скрытые элементы в вариант не включены.','']
for s in screens:
 v=s['variants'][0]
 map_lines.append(f"| [{s['id']}](screens/{s['id']}.png) | {s['label'].replace('|','/')} | `{v['page']}` | {v['userStep']} | {s['trigger'].replace('|','/')} |")
 texts += [f"## {s['id']} — {s['label']}",'',s['trigger'],'']
 for v in s['variants']:
  texts += ['### '+('Подробности' if v.get('details') else 'Обычный вид'),'',f"[PNG]({v['image']}) · [Полная высота]({v['fullImage']})",'']
  for w in v['widgets']:
   prefix=''
   if w['kind']=='button': prefix='**Кнопка'+(' (недоступна)' if not w.get('enabled') else '')+'**: '
   texts.append(prefix+w['text'].replace('\n','  \n'))
   texts.append('')
(OUT/'map.md').write_text('\n'.join(map_lines)+'\n')
(OUT/'texts.md').write_text('\n'.join(texts)+'\n')
(OUT/'README.md').write_text(f'''# Экраны мастера Excel MCP\n\nОткройте `index.html` для просмотра всех {len(screens)} состояний, поиска по текстам и переключения обычного/подробного вида.\n\n- `map.md` — карта переходов и наблюдения для рефакторинга.\n- `texts.md` — точные тексты и кнопки.\n- `manifest.json` — состояния и свойства интерфейса в JSON.\n- `screens/` — PNG текущего AppKit-интерфейса; `-details` означает раскрытые подробности, `-full` — полную высоту.\n- `source/` — снимок исходников, исходные тестовые сообщения и повторяемый экспорт.\n- `overview.png` — обзор основных экранов.\n\nЭкспорт синтетический. Настройки, сертификаты, Excel и установленное приложение не менялись. Временная копия рендерера имитирует состояние процесса для кнопок; продуктовая логика не правилась.\n\nПовторить из исходного репозитория: `python3 docs/exports/wizard-screens-2026-11-08/source/build_export.py`, затем `python3 docs/exports/wizard-screens-2026-11-08/source/make_gallery.py`. Требуются Swift/AppKit, Python и Pillow.\n''')
# Check every referenced image before packaging.
for s in screens:
 for v in s['variants']:
  for key in ['image','fullImage']:
   p=OUT/v[key]
   if not p.exists(): raise RuntimeError('Missing image: '+str(p))
   with Image.open(p) as im: im.verify()
try: font=ImageFont.truetype('/System/Library/Fonts/Supplemental/Arial.ttf',14)
except OSError: font=ImageFont.load_default()
core=['setup-00','setup-02','setup-03','setup-06','ssl-permission','ssl-allow','activation-restart','activation-open-excel','activation-waiting','activation-connected','activation-missing','activation-update','invitation-expired','operation-09','operation-11','error-timeout']
selected=[next(s for s in screens if s['id']==key) for key in core]
def sheet(items,target,columns=4):
 tw,th=266,288; caption=52; gap=16; rows=(len(items)+columns-1)//columns
 canvas=Image.new('RGB',(columns*(tw+gap)+gap,rows*(th+caption+gap)+gap),(24,27,22));draw=ImageDraw.Draw(canvas)
 for i,s in enumerate(items):
  x=gap+(i%columns)*(tw+gap);y=gap+(i//columns)*(th+caption+gap)
  with Image.open(OUT/s['variants'][0]['image']) as im:
   im=ImageOps.contain(im.convert('RGB'),(tw,th));canvas.paste(im,(x,y))
  label=s['label']
  for j in range(0,min(len(label),66),33):draw.text((x,y+th+5+(j//33)*18),label[j:j+33],font=font,fill=(240,232,207))
 canvas.save(target)
sheet(selected,OUT/'overview.png')
for group,items in collections.defaultdict(list).items(): pass
for group in sorted(set(s['group'] for s in screens)):
 sheet([s for s in screens if s['group']==group],OUT/('overview-'+group[:2]+'.png'))
archive=OUT.parent/(OUT.name+'.zip')
with zipfile.ZipFile(archive,'w',zipfile.ZIP_DEFLATED,compresslevel=6) as z:
 for p in OUT.rglob('*'):
  if p.is_file():z.write(p,Path(OUT.name)/p.relative_to(OUT))
print(json.dumps({'states':len(screens),'variants':sum(len(s['variants']) for s in screens),'pngs':len(list((OUT/'screens').glob('*.png'))),'archive_bytes':archive.stat().st_size},ensure_ascii=False))
