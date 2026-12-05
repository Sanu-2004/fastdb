// Read direct members of already validated JSON without converting numeric tokens.
export function jsonMembers(source: string, limit = 51): { key: string; source: string }[] {
  const tokens = /"(?:[^"\\]|\\.)*"|[{}\[\],:]|[^{}\[\],:"\s]+/g;
  const opener = tokens.exec(source)?.[0];
  if (opener !== "{" && opener !== "[") return [];
  const members: { key: string; source: string }[] = [];
  let member = tokens.exec(source);
  while (member && member[0] !== "}" && member[0] !== "]" && members.length < limit) {
    const key = opener === "{" ? JSON.parse(member[0]) as string : String(members.length);
    if (opener === "{") {
      tokens.exec(source); // colon
      member = tokens.exec(source);
    }
    if (!member) break;
    const start = member.index;
    let depth = member[0] === "{" || member[0] === "[" ? 1 : 0;
    while (depth > 0) {
      const token = tokens.exec(source)?.[0];
      if (token === undefined) throw new SyntaxError("Incomplete JSON value.");
      if (token === "{" || token === "[") depth++;
      if (token === "}" || token === "]") depth--;
    }
    members.push({ key, source: source.slice(start, tokens.lastIndex) });
    if (tokens.exec(source)?.[0] !== ",") break;
    member = tokens.exec(source);
  }
  return members;
}

export function jsonPointer(parent: string, member: string): string {
  return parent + "/" + member.replaceAll("~", "~0").replaceAll("/", "~1");
}
