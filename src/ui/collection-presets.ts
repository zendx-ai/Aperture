export const collectionSelectors = {
  content: "",
  articles: "article",
  rows: '[data-record], main li, [role="listitem"], tbody tr',
  links: "a[href]",
  headings: "h1,h2,h3,h4,h5,h6",
};
export type CollectionPreset = keyof typeof collectionSelectors;

export const collectionPresets = [
  {
    name: "Auto",
    selector: collectionSelectors.content,
    help: "Visible articles, marked records, main list items and paragraphs. Nested matches are skipped.",
  },
  {
    name: "Articles",
    selector: collectionSelectors.articles,
    help: "One record per visible article, including its text and first HTTP(S) link.",
  },
  {
    name: "List rows",
    selector: collectionSelectors.rows,
    help: "Visible marked records, list items and table body rows. Overlapping matches can repeat text.",
  },
  {
    name: "Links",
    selector: collectionSelectors.links,
    help: "Visible links with their text and HTTP(S) destination when available.",
  },
];
