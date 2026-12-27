// The same templates drive the examples and the closed management grammar.
// Names remain literal, even when a language places the profile first.
type Examples = [launch: string, task: string, dynamic: string, fixed: string];
const patterns: Record<string, Examples> = {
  en: [
    "Start profile {profile}",
    "Run task {task}",
    "Assign dynamic proxy {proxy} to profile {profile}",
    "Assign static proxy {proxy} to profile {profile} with IP {ip}",
  ],
  zh: [
    "启动配置 {profile}",
    "运行任务 {task}",
    "把动态代理 {proxy} 分配给配置 {profile}",
    "把静态代理 {proxy} 分配给配置 {profile}，IP {ip}",
  ],
  es: [
    "Abre el perfil {profile}",
    "Ejecuta la tarea {task}",
    "Asigna el proxy dinámico {proxy} al perfil {profile}",
    "Asigna el proxy estático {proxy} al perfil {profile} con IP {ip}",
  ],
  fr: [
    "Ouvre le profil {profile}",
    "Lance la tâche {task}",
    "Affecte le proxy dynamique {proxy} au profil {profile}",
    "Affecte le proxy statique {proxy} au profil {profile} avec IP {ip}",
  ],
  de: [
    "Starte Profil {profile}",
    "Starte Aufgabe {task}",
    "Weise dem Profil {profile} den dynamischen Proxy {proxy} zu",
    "Weise dem Profil {profile} den statischen Proxy {proxy} mit IP {ip} zu",
  ],
  pt: [
    "Abra o perfil {profile}",
    "Execute a tarefa {task}",
    "Atribua o proxy dinâmico {proxy} ao perfil {profile}",
    "Atribua o proxy estático {proxy} ao perfil {profile} com IP {ip}",
  ],
  ar: [
    "افتح الملف الشخصي {profile}",
    "شغل المهمة {task}",
    "خصص الوكيل الديناميكي {proxy} للملف الشخصي {profile}",
    "خصص الوكيل الثابت {proxy} للملف الشخصي {profile} بعنوان IP {ip}",
  ],
  hi: [
    "प्रोफ़ाइल {profile} खोलें",
    "कार्य {task} चलाएँ",
    "प्रोफ़ाइल {profile} को डायनेमिक प्रॉक्सी {proxy} दें",
    "प्रोफ़ाइल {profile} को स्थिर प्रॉक्सी {proxy} और आईपी {ip} दें",
  ],
  ja: [
    "プロファイル{profile}を開く",
    "タスク{task}を実行",
    "プロファイル{profile}に動的プロキシ{proxy}を割り当てる",
    "プロファイル{profile}に固定プロキシ{proxy}とIP{ip}を割り当てる",
  ],
  ko: [
    "프로필 {profile} 열기",
    "작업 {task} 실행",
    "프로필 {profile}에 동적 프록시 {proxy} 할당",
    "프로필 {profile}에 고정 프록시 {proxy} 및 IP {ip} 할당",
  ],
  ru: [
    "Открой профиль {profile}",
    "Запусти задачу {task}",
    "Назначь динамический прокси {proxy} профилю {profile}",
    "Назначь статический прокси {proxy} профилю {profile} с IP {ip}",
  ],
  it: [
    "Apri il profilo {profile}",
    "Esegui attività {task}",
    "Assegna il proxy dinamico {proxy} al profilo {profile}",
    "Assegna il proxy statico {proxy} al profilo {profile} con IP {ip}",
  ],
  nl: [
    "Open profiel {profile}",
    "Start taak {task}",
    "Wijs de dynamische proxy {proxy} toe aan profiel {profile}",
    "Wijs de statische proxy {proxy} toe aan profiel {profile} met IP {ip}",
  ],
  pl: [
    "Otwórz profil {profile}",
    "Uruchom zadanie {task}",
    "Przypisz dynamiczne proxy {proxy} do profilu {profile}",
    "Przypisz statyczne proxy {proxy} do profilu {profile} z IP {ip}",
  ],
  tr: [
    "{profile} profilini aç",
    "{task} görevini çalıştır",
    "{profile} profiline dinamik proxy {proxy} ata",
    "{profile} profiline statik proxy {proxy} ve IP {ip} ata",
  ],
  uk: [
    "Відкрий профіль {profile}",
    "Запусти завдання {task}",
    "Признач динамічний проксі {proxy} профілю {profile}",
    "Признач статичний проксі {proxy} профілю {profile} з IP {ip}",
  ],
};

export function managementExamples(
  language: string,
  names: { profile?: string; proxy?: string; task?: string } = {},
) {
  const values = patterns[language.split("-")[0]] ?? patterns.en;
  return values.map((template) =>
    template
      .replace("{profile}", () => names.profile ?? "Research")
      .replace("{task}", () => names.task ?? "Headlines")
      .replace("{proxy}", () => names.proxy ?? "Office")
      .replace("{ip}", "203.0.113.7"),
  );
}

// English and Mandarin also handle common speech aliases and punctuation.
const localized = Object.entries(patterns)
  .filter(([id]) => id !== "en" && id !== "zh")
  .flatMap(([, templates]) =>
    templates.map((template) => {
      const parts = template.split(/\{(\w+)\}/);
      const pattern = parts
        .map((part, i) => (i % 2 ? "(?<" + part + ">.{1,120}?)" : part.replaceAll(" ", "\\s+")))
        .join("");
      return new RegExp("^" + pattern + (template.endsWith("}") ? "" : "[.。।]?") + "$", "iu");
    }),
  );

export function localizedManagement(text: string) {
  for (const pattern of localized) {
    const found = pattern.exec(text);
    if (found?.groups) return found.groups;
  }
  return null;
}

const assignmentWords = Object.values(patterns)
  .flatMap((row) => row.slice(2).map((template) => template.split("{")[0].trim().toLowerCase()))
  .filter(Boolean);
export function startsAssignment(text: string) {
  const words = text.toLowerCase();
  return assignmentWords.some((prefix) => words.startsWith(prefix));
}
