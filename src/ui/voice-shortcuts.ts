// Closed phrases only. Do not translate arbitrary names, labels or values.
// The first spelling of each phrase is used in the editable examples.
type Vocabulary = [
  connector: string,
  all: string,
  numbered: string,
  down: string,
  up: string,
  articles: string,
  links: string,
  controls: string,
];
const commands = [
  "scroll down",
  "scroll up",
  "collect articles",
  "collect links",
  "show controls",
] as const;
const phrases: Record<string, Vocabulary> = {
  en: ["then|and then", "All windows", "Window #", ...commands],
  zh: [
    "然后|然後|接着|接著",
    "所有窗口",
    "窗口#",
    "向下滚动",
    "向上滚动",
    "采集文章",
    "采集链接",
    "查看控件",
  ],
  es: [
    "luego|y luego",
    "en todas las ventanas|todas las ventanas",
    "ventana #|en la ventana #",
    "desplázate hacia abajo|desplazate hacia abajo|baja",
    "desplázate hacia arriba|sube",
    "recopila artículos|extrae artículos",
    "recopila enlaces|extrae enlaces",
    "muestra los controles",
  ],
  fr: [
    "puis|et puis",
    "dans toutes les fenêtres|toutes les fenêtres",
    "fenêtre #|dans la fenêtre #",
    "fais défiler vers le bas|fait défiler vers le bas|défiler vers le bas",
    "fais défiler vers le haut|défiler vers le haut",
    "collecte les articles",
    "collecte les liens",
    "affiche les commandes",
  ],
  de: [
    "dann|und dann",
    "in allen Fenstern|alle Fenster",
    "Fenster #|in Fenster #",
    "nach unten scrollen|scrolle nach unten",
    "nach oben scrollen|scrolle nach oben",
    "Artikel sammeln",
    "Links sammeln",
    "Steuerelemente anzeigen",
  ],
  pt: [
    "depois|e depois",
    "em todas as janelas|todas as janelas",
    "janela #|na janela #",
    "role para baixo|rolar para baixo",
    "role para cima|rolar para cima",
    "colete artigos",
    "colete links",
    "mostre os controles",
  ],
  ar: [
    "ثم",
    "في جميع النوافذ|جميع النوافذ",
    "النافذة #|في النافذة #",
    "مرر إلى الأسفل|مرر للأسفل",
    "مرر إلى الأعلى|مرر للأعلى",
    "اجمع المقالات",
    "اجمع الروابط",
    "اعرض عناصر التحكم",
  ],
  hi: [
    "फिर|और फिर",
    "सभी विंडो में|सभी विंडोज़ में",
    "विंडो # में|विंडो #",
    "नीचे स्क्रॉल करें",
    "ऊपर स्क्रॉल करें",
    "लेख एकत्र करें",
    "लिंक एकत्र करें",
    "नियंत्रण दिखाएँ",
  ],
  ja: [
    "次に",
    "すべてのウィンドウで|全てのウィンドウで|全てのwindowで",
    "ウィンドウ#で|ウィンドウ#",
    "下にスクロールしてください|下にスクロール",
    "上にスクロールしてください|上にスクロール",
    "記事を収集|記事を集めて",
    "リンクを収集|リンクを集めて",
    "コントロールを表示",
  ],
  ko: [
    "그다음|그 다음",
    "모든 창에서|모든 창",
    "창 #에서|창 #",
    "아래로 스크롤하세요|아래로 스크롤 하세요|아래로 스크롤",
    "위로 스크롤하세요|위로 스크롤 하세요|위로 스크롤",
    "기사 수집",
    "링크 수집",
    "컨트롤 표시",
  ],
  ru: [
    "затем|и затем",
    "во всех окнах|все окна",
    "окно #|в окне #",
    "прокрути вниз|прокрутите вниз",
    "прокрути вверх|прокрутите вверх",
    "собери статьи",
    "собери ссылки",
    "покажи элементы управления",
  ],
  it: [
    "poi|e poi",
    "in tutte le finestre|tutte le finestre",
    "finestra #|nella finestra #",
    "scorri verso il basso|scorri in basso",
    "scorri verso l’alto|scorri verso l'alto|scorri in alto",
    "raccogli gli articoli",
    "raccogli i link",
    "mostra i controlli",
  ],
  nl: [
    "daarna|en daarna",
    "in alle vensters|alle vensters",
    "venster #|in venster #",
    "scroll omlaag|scroll naar beneden",
    "scroll omhoog|scroll naar boven",
    "verzamel artikelen",
    "verzamel links",
    "toon bedieningselementen",
  ],
  pl: [
    "następnie|a następnie",
    "we wszystkich oknach|wszystkie okna",
    "okno #|w oknie #",
    "przewiń w dół",
    "przewiń w górę",
    "zbierz artykuły",
    "zbierz linki",
    "pokaż elementy sterujące",
  ],
  tr: [
    "sonra|ve sonra",
    "tüm pencerelerde|tüm pencereler",
    "pencere #",
    "aşağı kaydır",
    "yukarı kaydır",
    "makaleleri topla",
    "bağlantıları topla",
    "denetimleri göster",
  ],
  uk: [
    "потім|а потім",
    "у всіх вікнах|в усіх вікнах|усі вікна",
    "вікно #|у вікні #",
    "прокрути вниз|прокрутіть вниз",
    "прокрути вгору|прокрутіть вгору",
    "збери статті",
    "збери посилання",
    "покажи елементи керування",
  ],
};

// English and Mandarin use the full command parser. The other language
// examples use the same vocabulary as the literal shortcut matcher.
function makeExamples(base: string, row: Vocabulary) {
  const [then, all, numbered, down, up, articles, links, controls] = row.map(
    (value) => value.split("|")[0],
  );
  const first = (value: string) => value.charAt(0).toUpperCase() + value.slice(1);
  const comma = base === "ja" ? "" : base === "zh" ? "，" : base === "ar" ? "، " : ", ";
  const join = base === "ja" ? "、" + then : base === "zh" ? then : " " + then + " ";
  const group = first(all) + comma;
  return {
    language: base,
    down: first(down),
    up: first(up),
    numbered: (number: number) => first(numbered.replace("#", String(number))) + comma + down,
    controls: first(controls),
    articles: first(articles),
    links: first(links),
    allArticles: group + articles,
    scrollCollect: group + down + join + articles,
    collectBoth: group + articles + join + links,
    connector: then,
  };
}

const examples = new Map(
  Object.entries(phrases).map(([language, row]) => [language, makeExamples(language, row)]),
);
export const englishShortcuts = examples.get("en")!;

const vocabulary = Object.entries(phrases).map(([language, row]) => {
  const [then, ...entries] = row;
  const space = language === "ja" || language === "zh" ? "" : " ";
  const [all, numbered, ...actions] = entries.map((value) => value.toLowerCase().split("|"));
  // Only the fixed, built-in connector choices form this expression.
  const separator = new RegExp(space + "(?:" + then + ")" + space, "u");
  return { language, separator, space, all, numbered, actions };
});

export function shortcutExamples(language: string) {
  return examples.get(language.split("-")[0]) ?? null;
}

function matchAction(
  clean: string,
  { space, all, numbered, actions }: (typeof vocabulary)[number],
) {
  for (const [index, words] of actions.entries()) {
    for (const action of words) {
      if (clean === action) return commands[index];
      const target = clean.startsWith(action + space)
        ? clean.slice(action.length).trim()
        : clean.endsWith(space + action)
          ? clean.slice(0, -action.length).trim()
          : "";
      if (!target) continue;
      if (all.includes(target)) return "All windows, " + commands[index];
      const number = /\d{1,3}/.exec(target);
      if (number && numbered.includes(target.replace(number[0], "#")))
        return "Window " + number[0] + ", " + commands[index];
    }
  }
  return null;
}

function normalized(text: string) {
  return text
    .normalize("NFKC")
    .toLowerCase()
    .replace(/[,،、]+/g, " ")
    .replace(/\s+/g, " ")
    .trim();
}

function matchClause(part: string, words: (typeof vocabulary)[number]) {
  return matchAction(
    part
      .trim()
      .replace(/[.!?。！？।]+$/u, "")
      .trim(),
    words,
  );
}

// Count a recognized prefix only. A connector in a label or a dictated value
// is not evidence of a missing action. Never guess what the next step meant.
export function shortcutStepFloor(text: string): number {
  const clean = normalized(text);
  for (const words of vocabulary) {
    const parts = clean.split(words.separator);
    let count = 1;
    while (count < parts.length && matchClause(parts[count - 1], words)) count++;
    if (count > 1) return count;
  }
  return 1;
}

export function localSteps(text: string): string[] | null {
  const clean = normalized(text);
  // A connector can also be part of a name or value. Expand a sequence only
  // when every clause is a closed phrase in the very same language.
  for (const words of vocabulary) {
    if (words.language === "en" || words.language === "zh") continue;
    const steps = clean.split(words.separator).map((part) => matchClause(part, words));
    if (steps.every((step) => step !== null)) return steps;
  }
  return null;
}
