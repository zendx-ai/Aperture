// Closed phrases only. Do not translate arbitrary names, labels or values.
// The first action in each group is also the example shown in Voice settings.
type Vocabulary = [
  all: string,
  numbered: string,
  down: string,
  up: string,
  articles: string,
  links: string,
  controls: string,
];
const commands = ["scroll down", "scroll up", "collect articles", "collect links", "show controls"];
const phrases: Record<string, Vocabulary> = {
  es: [
    "en todas las ventanas|todas las ventanas",
    "ventana #|en la ventana #",
    "desplázate hacia abajo|desplazate hacia abajo|baja",
    "desplázate hacia arriba|sube",
    "recopila artículos|extrae artículos",
    "recopila enlaces|extrae enlaces",
    "muestra los controles",
  ],
  fr: [
    "dans toutes les fenêtres|toutes les fenêtres",
    "fenêtre #|dans la fenêtre #",
    "fais défiler vers le bas|fait défiler vers le bas|défiler vers le bas",
    "fais défiler vers le haut|défiler vers le haut",
    "collecte les articles",
    "collecte les liens",
    "affiche les commandes",
  ],
  de: [
    "in allen fenstern|alle fenster",
    "fenster #|in fenster #",
    "nach unten scrollen|scrolle nach unten",
    "nach oben scrollen|scrolle nach oben",
    "artikel sammeln",
    "links sammeln",
    "steuerelemente anzeigen",
  ],
  pt: [
    "em todas as janelas|todas as janelas",
    "janela #|na janela #",
    "role para baixo|rolar para baixo",
    "role para cima|rolar para cima",
    "colete artigos",
    "colete links",
    "mostre os controles",
  ],
  ar: [
    "في جميع النوافذ|جميع النوافذ",
    "النافذة #|في النافذة #",
    "مرر إلى الأسفل|مرر للأسفل",
    "مرر إلى الأعلى|مرر للأعلى",
    "اجمع المقالات",
    "اجمع الروابط",
    "اعرض عناصر التحكم",
  ],
  hi: [
    "सभी विंडो में|सभी विंडोज़ में",
    "विंडो # में|विंडो #",
    "नीचे स्क्रॉल करें",
    "ऊपर स्क्रॉल करें",
    "लेख एकत्र करें",
    "लिंक एकत्र करें",
    "नियंत्रण दिखाएँ",
  ],
  ja: [
    "すべてのウィンドウで|全てのウィンドウで|全てのwindowで",
    "ウィンドウ#で|ウィンドウ#",
    "下にスクロールしてください|下にスクロール",
    "上にスクロールしてください|上にスクロール",
    "記事を収集|記事を集めて",
    "リンクを収集|リンクを集めて",
    "コントロールを表示",
  ],
  ko: [
    "모든 창에서|모든 창",
    "창 #에서|창 #",
    "아래로 스크롤하세요|아래로 스크롤 하세요|아래로 스크롤",
    "위로 스크롤하세요|위로 스크롤 하세요|위로 스크롤",
    "기사 수집",
    "링크 수집",
    "컨트롤 표시",
  ],
  ru: [
    "во всех окнах|все окна",
    "окно #|в окне #",
    "прокрути вниз|прокрутите вниз",
    "прокрути вверх|прокрутите вверх",
    "собери статьи",
    "собери ссылки",
    "покажи элементы управления",
  ],
  it: [
    "in tutte le finestre|tutte le finestre",
    "finestra #|nella finestra #",
    "scorri verso il basso|scorri in basso",
    "scorri verso l’alto|scorri verso l'alto|scorri in alto",
    "raccogli gli articoli",
    "raccogli i link",
    "mostra i controlli",
  ],
  nl: [
    "in alle vensters|alle vensters",
    "venster #|in venster #",
    "scroll omlaag|scroll naar beneden",
    "scroll omhoog|scroll naar boven",
    "verzamel artikelen",
    "verzamel links",
    "toon bedieningselementen",
  ],
  pl: [
    "we wszystkich oknach|wszystkie okna",
    "okno #|w oknie #",
    "przewiń w dół",
    "przewiń w górę",
    "zbierz artykuły",
    "zbierz linki",
    "pokaż elementy sterujące",
  ],
  tr: [
    "tüm pencerelerde|tüm pencereler",
    "pencere #",
    "aşağı kaydır",
    "yukarı kaydır",
    "makaleleri topla",
    "bağlantıları topla",
    "denetimleri göster",
  ],
  uk: [
    "у всіх вікнах|в усіх вікнах|усі вікна",
    "вікно #|у вікні #",
    "прокрути вниз|прокрутіть вниз",
    "прокрути вгору|прокрутіть вгору",
    "збери статті",
    "збери посилання",
    "покажи елементи керування",
  ],
};

export function shortcutExample(language: string) {
  const base = language.split("-")[0];
  if (base === "zh") return "所有窗口，采集文章";
  if (base === "en") return "All windows, collect articles";
  const row = phrases[base];
  if (!row) return null;
  return row[0].split("|")[0] + (base === "ja" ? "" : ", ") + row[4].split("|")[0];
}

export function localShortcut(text: string): string | null {
  // Bound the lookup to one literal action and at most one window phrase.
  const clean = text
    .normalize("NFKC")
    .toLowerCase()
    .replace(/[.!?。！？।]+$/u, "")
    .replace(/[,،、]+/g, " ")
    .replace(/\s+/g, " ")
    .trim();
  for (const [language, [all, numbered, ...actions]] of Object.entries(phrases)) {
    const space = language === "ja" ? "" : " ";
    for (const [index, word] of actions.entries()) {
      for (const action of word.split("|")) {
        if (clean === action) return commands[index];
        const target = clean.startsWith(action + space)
          ? clean.slice(action.length).trim()
          : clean.endsWith(space + action)
            ? clean.slice(0, -action.length).trim()
            : "";
        if (!target) continue;
        if (all.split("|").includes(target)) return "All windows, " + commands[index];
        const number = /\d{1,3}/.exec(target);
        if (number && numbered.split("|").includes(target.replace(number[0], "#")))
          return "Window " + number[0] + ", " + commands[index];
      }
    }
  }
  return null;
}
