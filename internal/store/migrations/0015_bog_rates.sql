-- Bank of Georgia's own (commercial) rates, GEL per 1 unit. A foreign
-- payment from a BoG GEL card is charged at its sell rate, a refund at its
-- buy rate, not at NBG's: until the statement books the exact GEL amount,
-- these make the capture's estimate close. BoG publishes only the current
-- rate, so a day's row is the last one fetched that day.
CREATE TABLE bog_rates (
    date     TEXT NOT NULL,  -- YYYY-MM-DD, Tbilisi
    currency TEXT NOT NULL,
    buy      REAL NOT NULL,
    sell     REAL NOT NULL,
    PRIMARY KEY (date, currency)
);
