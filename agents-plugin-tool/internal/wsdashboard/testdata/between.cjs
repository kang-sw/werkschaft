function between(src, start, end) {
  const startIndex = src.indexOf(start);
  if (startIndex < 0) throw new Error('between: missing start marker ' + JSON.stringify(start));
  const endIndex = src.indexOf(end);
  if (endIndex < 0) throw new Error('between: missing end marker ' + JSON.stringify(end));
  if (endIndex < startIndex) {
    throw new Error('between: end marker ' + JSON.stringify(end) + ' precedes start marker ' + JSON.stringify(start));
  }
  return src.slice(startIndex, endIndex);
}

module.exports = { between };
