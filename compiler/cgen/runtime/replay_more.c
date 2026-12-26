        if (chd_more && c == ' ') {
            if (ungetc(c, chd_record) == EOF) _Exit(103);
            chd_text[i] = 0;
            return chd_text;
        }
